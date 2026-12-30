---- MODULE ParCommitter ----
(***************************************************************************)
(* Committer-based parallel BFS of goat (used when liveness is checked, or *)
(* after a level-synchronous fallback).                                    *)
(*                                                                         *)
(* Models:                                                                 *)
(*   check/par.go:84-118   slots: append-only queue, n published last      *)
(*   check/par.go:121-164  par / fpSet: committer-only writes, worker has()*)
(*   check/par.go:188-293  expand: known = seen.has(fp); invariant verdict *)
(*                         only for states not known; fallback on         *)
(*                         ErrNewString                                    *)
(*   check/par.go:301-326  worker loop: load next, load n, CAS a batch,    *)
(*                         RLock evalMu, expand, ready.Store, RUnlock      *)
(*   check/par.go:348-447  runParallel committer: ctx/limit check, spin on *)
(*                         ready, dedupe, numbering, stop, deferred        *)
(*                         stop.Store + wg.Wait                            *)
(*   check/par.go:456-462  expandHere: evalMu.Lock for fallbacks           *)
(*   check/check.go:63-67, 236-243  checkLimit, stop (panic errStop)       *)
(*   check/check.go:398-484 the sequential search, as the reference        *)
(*                                                                         *)
(* Abstractions: the state graph is a fixed 4-node graph; fingerprints are *)
(* the states themselves (no collisions); a worker expands one queue item  *)
(* atomically (seen only grows, so the per-successor reads of has() are    *)
(* covered by reading at any time between claim and ready); the committer  *)
(* replays one item atomically; implied actions, constraints, evaluation   *)
(* errors and statistics are left out; ctx cancellation is a committer step*)
(* that ends the search with no result. Go's RWMutex is writer-preferring. *)
(***************************************************************************)
EXTENDS Naturals, Sequences, FiniteSets

CONSTANTS Workers, B, Bad, MaxStates, FB, Deadlock, Cancel

States == 1..4
Init0 == 1
\* successors in action order
SuccSeq == [s \in States |->
              CASE s = 1 -> <<2, 3>>
                [] s = 2 -> <<3, 4>>
                [] s = 3 -> <<4, 1>>
                [] s = 4 -> <<>>]

Range(f) == {f[i] : i \in DOMAIN f}

\* ---- the sequential search (check/check.go:466-484) ----
RECURSIVE Proc(_, _, _)
Proc(qq, ss, k) ==
  IF k > Len(ss) THEN [q |-> qq, stop |-> <<"none", 0>>]
  ELSE IF ss[k] \in Range(qq) THEN Proc(qq, ss, k + 1)
  ELSE IF ss[k] \in Bad THEN [q |-> Append(qq, ss[k]), stop |-> <<"invariant", ss[k]>>]
  ELSE Proc(Append(qq, ss[k]), ss, k + 1)

RECURSIVE SeqRun(_, _)
SeqRun(qq, p) ==
  IF p > Len(qq) THEN <<"ok", 0>>
  ELSE IF MaxStates > 0 /\ Len(qq) >= MaxStates THEN <<"state-limit", 0>>
  ELSE LET R == Proc(qq, SuccSeq[qq[p]], 1) IN
       IF R.stop[1] # "none" THEN R.stop
       ELSE IF SuccSeq[qq[p]] = <<>> /\ Deadlock THEN <<"deadlock", qq[p]>>
       ELSE SeqRun(R.q, p + 1)

SeqResult == SeqRun(<<Init0>>, 1)

N == Cardinality(States)
Idx == 1..N

VARIABLES
  q,        \* committed queue (state per slot); Len(q) is slots.n
  next,     \* next slot for workers to claim (0-based like the Go code)
  ready,    \* slot -> ready flag
  exp,      \* slot -> expansion [fb, ss]; ss is a sequence of [st, known]
  seen,     \* fpSet contents
  pos,      \* committer position (0-based)
  cpc,      \* committer pc
  result,
  stop,     \* par.stop
  wpc,      \* worker pc
  wlo, whi, \* claimed batch (worker local); wlo is also the snapshot of next
  wcur,     \* item being expanded
  readers,  \* evalMu readers
  writer,   \* evalMu: "none", "waiting", "held"
  badVerdict \* a new state was committed whose invariant verdict was not computed

vars == <<q, next, ready, exp, seen, pos, cpc, result, stop, wpc, wlo, whi, wcur,
          readers, writer, badVerdict>>

Expansion(s, sn) ==
  [fb |-> s \in FB,
   ss |-> IF s \in FB THEN <<>>
          ELSE [k \in 1..Len(SuccSeq[s]) |-> [st |-> SuccSeq[s][k], known |-> SuccSeq[s][k] \in sn]]]

NoExp == [fb |-> FALSE, ss |-> <<>>]

Init ==
  /\ q = <<Init0>>
  /\ next = 0
  /\ ready = [i \in Idx |-> FALSE]
  /\ exp = [i \in Idx |-> NoExp]
  /\ seen = {Init0}
  /\ pos = 0
  /\ cpc = "loop"
  /\ result = <<"none", 0>>
  /\ stop = FALSE
  /\ wpc = [w \in Workers |-> "top"]
  /\ wlo = [w \in Workers |-> 0]
  /\ whi = [w \in Workers |-> 0]
  /\ wcur = [w \in Workers |-> 0]
  /\ readers = 0
  /\ writer = "none"
  /\ badVerdict = FALSE

\* ---------------- workers (check/par.go:301-326) ----------------
WTop(w) ==
  /\ wpc[w] = "top"
  /\ IF stop
       THEN wpc' = [wpc EXCEPT ![w] = "exited"] /\ UNCHANGED <<wlo, whi>>
       ELSE \* pos := next.Load(); n := q.n.Load()
            /\ wlo' = [wlo EXCEPT ![w] = next]
            /\ whi' = [whi EXCEPT ![w] = Len(q)]
            /\ wpc' = [wpc EXCEPT ![w] = "cas"]
  /\ UNCHANGED <<q, next, ready, exp, seen, pos, cpc, result, stop, wcur, readers, writer, badVerdict>>

WCas(w) ==
  /\ wpc[w] = "cas"
  /\ IF wlo[w] >= whi[w]
       THEN wpc' = [wpc EXCEPT ![w] = "top"] /\ UNCHANGED <<next, whi>>  \* idle: Gosched/Sleep
       ELSE LET end == IF wlo[w] + B < whi[w] THEN wlo[w] + B ELSE whi[w] IN
            IF next = wlo[w]
              THEN /\ next' = end
                   /\ whi' = [whi EXCEPT ![w] = end]
                   /\ wpc' = [wpc EXCEPT ![w] = "rlock"]
              ELSE /\ wpc' = [wpc EXCEPT ![w] = "top"] /\ UNCHANGED <<next, whi>>
  /\ UNCHANGED <<q, ready, exp, seen, pos, cpc, result, stop, wlo, wcur, readers, writer, badVerdict>>

WRLock(w) ==
  /\ wpc[w] = "rlock"
  /\ writer = "none"
  /\ readers' = readers + 1
  /\ wcur' = [wcur EXCEPT ![w] = wlo[w]]
  /\ wpc' = [wpc EXCEPT ![w] = "expand"]
  /\ UNCHANGED <<q, next, ready, exp, seen, pos, cpc, result, stop, wlo, whi, writer, badVerdict>>

WExpand(w) ==
  /\ wpc[w] = "expand"
  /\ IF wcur[w] < whi[w]
       THEN LET i == wcur[w] + 1 IN   \* slot index, 1-based
            /\ exp' = [exp EXCEPT ![i] = Expansion(q[i], seen)]
            /\ wpc' = [wpc EXCEPT ![w] = "ready"]
            /\ UNCHANGED <<readers>>
       ELSE /\ readers' = readers - 1
            /\ wpc' = [wpc EXCEPT ![w] = "top"]
            /\ UNCHANGED <<exp>>
  /\ UNCHANGED <<q, next, ready, seen, pos, cpc, result, stop, wlo, whi, wcur, writer, badVerdict>>

WReady(w) ==
  /\ wpc[w] = "ready"
  /\ ready' = [ready EXCEPT ![wcur[w] + 1] = TRUE]
  /\ wcur' = [wcur EXCEPT ![w] = wcur[w] + 1]
  /\ wpc' = [wpc EXCEPT ![w] = "expand"]
  /\ UNCHANGED <<q, next, exp, seen, pos, cpc, result, stop, wlo, whi, readers, writer, badVerdict>>

\* ---------------- committer (check/par.go:348-447) ----------------
Halt(r) == /\ result' = r /\ cpc' = "halting"

CLoop ==
  /\ cpc = "loop"
  /\ IF MaxStates > 0 /\ Len(q) >= MaxStates
       THEN Halt(<<"state-limit", 0>>)
       ELSE IF pos >= Len(q)
         THEN Halt(<<"ok", 0>>)
         ELSE cpc' = "wait" /\ UNCHANGED result
  /\ UNCHANGED <<q, next, ready, exp, seen, pos, stop, wpc, wlo, whi, wcur, readers, writer, badVerdict>>

CCancel ==
  /\ Cancel
  /\ cpc = "loop"
  /\ Halt(<<"canceled", 0>>)
  /\ UNCHANGED <<q, next, ready, exp, seen, pos, stop, wpc, wlo, whi, wcur, readers, writer, badVerdict>>

CWait ==
  /\ cpc = "wait"
  /\ ready[pos + 1]
  /\ cpc' = IF exp[pos + 1].fb THEN "lock" ELSE "commit"
  /\ UNCHANGED <<q, next, ready, exp, seen, pos, result, stop, wpc, wlo, whi, wcur, readers, writer, badVerdict>>

CLock ==
  /\ cpc = "lock"
  /\ writer = "none"
  /\ writer' = "waiting"
  /\ cpc' = "locked"
  /\ UNCHANGED <<q, next, ready, exp, seen, pos, result, stop, wpc, wlo, whi, wcur, readers, badVerdict>>

CLocked ==
  /\ cpc = "locked"
  /\ readers = 0
  /\ writer' = "held"
  \* expandHere: with strings thawed the committer's own expansion never falls back
  /\ exp' = [exp EXCEPT ![pos + 1] =
               [fb |-> FALSE,
                ss |-> [k \in 1..Len(SuccSeq[q[pos + 1]]) |->
                          [st |-> SuccSeq[q[pos + 1]][k], known |-> SuccSeq[q[pos + 1]][k] \in seen]]]]
  /\ cpc' = "unlock"
  /\ UNCHANGED <<q, next, ready, seen, pos, result, stop, wpc, wlo, whi, wcur, readers, badVerdict>>

CUnlock ==
  /\ cpc = "unlock"
  /\ writer' = "none"
  /\ cpc' = "commit"
  /\ UNCHANGED <<q, next, ready, exp, seen, pos, result, stop, wpc, wlo, whi, wcur, readers, badVerdict>>

\* the loop over exp.succs, one item, in the committer's order
RECURSIVE Commit(_, _, _, _)
Commit(qq, sn, ss, k) ==
  IF k > Len(ss) THEN [q |-> qq, seen |-> sn, stop |-> <<"none", 0>>, bad |-> FALSE]
  ELSE IF ss[k].st \in sn THEN Commit(qq, sn, ss, k + 1)
  ELSE IF ss[k].known THEN [q |-> qq, seen |-> sn, stop |-> <<"none", 0>>, bad |-> TRUE]
  ELSE IF ss[k].st \in Bad
    THEN [q |-> Append(qq, ss[k].st), seen |-> sn \cup {ss[k].st}, stop |-> <<"invariant", ss[k].st>>, bad |-> FALSE]
  ELSE Commit(Append(qq, ss[k].st), sn \cup {ss[k].st}, ss, k + 1)

CCommit ==
  /\ cpc = "commit"
  /\ LET ss == exp[pos + 1].ss
         R == Commit(q, seen, ss, 1) IN
     /\ q' = R.q
     /\ seen' = R.seen
     /\ badVerdict' = (badVerdict \/ R.bad)
     /\ pos' = pos + 1
     /\ exp' = [exp EXCEPT ![pos + 1] = NoExp]
     /\ IF R.stop[1] # "none" THEN Halt(R.stop)
        ELSE IF ss = <<>> /\ Deadlock THEN Halt(<<"deadlock", q[pos + 1]>>)
        ELSE cpc' = "loop" /\ UNCHANGED result
  /\ UNCHANGED <<next, ready, stop, wpc, wlo, whi, wcur, readers, writer>>

\* deferred: p.stop.Store(true); wg.Wait()
CHalting ==
  /\ cpc = "halting"
  /\ stop' = TRUE
  /\ cpc' = "waitwg"
  /\ UNCHANGED <<q, next, ready, exp, seen, pos, result, wpc, wlo, whi, wcur, readers, writer, badVerdict>>

CWaitWG ==
  /\ cpc = "waitwg"
  /\ \A w \in Workers : wpc[w] = "exited"
  /\ cpc' = "done"
  /\ UNCHANGED <<q, next, ready, exp, seen, pos, result, stop, wpc, wlo, whi, wcur, readers, writer, badVerdict>>

Done == cpc = "done" /\ UNCHANGED vars

Worker(w) == WTop(w) \/ WCas(w) \/ WRLock(w) \/ WExpand(w) \/ WReady(w)
Committer == CLoop \/ CCancel \/ CWait \/ CLock \/ CLocked \/ CUnlock \/ CCommit \/ CHalting \/ CWaitWG

Next == Committer \/ (\E w \in Workers : Worker(w)) \/ Done

Spec == Init /\ [][Next]_vars /\ WF_vars(Committer) /\ \A w \in Workers : WF_vars(Worker(w))

\* ---------------- properties ----------------
TypeOK ==
  /\ Len(q) <= N /\ next <= Len(q) /\ pos <= Len(q)
  /\ readers \in 0..Cardinality(Workers)
  /\ writer \in {"none", "waiting", "held"}

\* the committer never consumes a slot that is not ready (check/par.go:384-388)
ConsumeReady == cpc \in {"commit", "lock", "locked", "unlock"} => ready[pos + 1]
\* a worker never writes a slot after it was published (single writer per slot)
NoDoubleClaim == \A w1, w2 \in Workers : w1 # w2 /\ wpc[w1] \in {"expand", "ready"} /\ wpc[w2] \in {"expand", "ready"}
                   => {i \in Idx : wcur[w1] < i /\ i <= whi[w1]} \cap {i \in Idx : wcur[w2] < i /\ i <= whi[w2]} = {}
\* fallback expansions run with every worker paused (check/par.go:456-462)
FallbackExclusive == writer = "held" => readers = 0
\* a new state always carries its invariant verdict (succ.inv /= -2)
VerdictAvailable == ~badVerdict
\* the result is the one of the sequential search (check/par.go:17-20)
SameAsSequential == cpc = "done" /\ result[1] # "canceled" => result = SeqResult

\* the search ends and every worker goroutine exits
Terminates == <>(cpc = "done" /\ \A w \in Workers : wpc[w] = "exited")
====
