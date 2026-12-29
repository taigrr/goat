---- MODULE SimPar ----
(***************************************************************************)
(* Parallel simulation of goat: workers generate behaviours by index, the  *)
(* committer commits them in index order and stops at the first violation. *)
(*                                                                         *)
(* Models:                                                                 *)
(*   check/simpar.go:15-81   runParallel: next.Add, limit CAS-min, buffered*)
(*                           results channel (2*Workers), quit, pending    *)
(*                           map, deferred close(quit) + wg.Wait           *)
(*   check/simpar.go:83-105  frozenBehaviour (retry under the write lock;  *)
(*                           reduced to an atomic step)                    *)
(*   check/simulate.go:88-108 commit panics errStop on a violation         *)
(*                                                                         *)
(* Abstractions: Num behaviours (finite); a behaviour is either a          *)
(* violation (index in Viol) or not; ctx cancellation is a committer step. *)
(***************************************************************************)
EXTENDS Integers, Sequences, FiniteSets

CONSTANTS Workers, Num, Viol, Cancel

Cap == 2 * Cardinality(Workers)
Idx == 0..(Num - 1)

VARIABLES next, limit, results, pending, want, cpc, quit, wpc, widx, committed, outcome

vars == <<next, limit, results, pending, want, cpc, quit, wpc, widx, committed, outcome>>

Init ==
  /\ next = 0 /\ limit = Num /\ results = <<>> /\ pending = {} /\ want = 0
  /\ cpc = "loop" /\ quit = FALSE
  /\ wpc = [w \in Workers |-> "top"] /\ widx = [w \in Workers |-> 0]
  /\ committed = {} /\ outcome = -3

\* idx := next.Add(1) - 1; if idx >= limit.Load() return
WTop(w) ==
  /\ wpc[w] = "top"
  /\ next' = next + 1 /\ widx' = [widx EXCEPT ![w] = next]
  /\ wpc' = [wpc EXCEPT ![w] = "check"]
  /\ UNCHANGED <<limit, results, pending, want, cpc, quit, committed, outcome>>

WCheck(w) ==
  /\ wpc[w] = "check"
  /\ wpc' = [wpc EXCEPT ![w] = IF widx[w] >= limit THEN "exited" ELSE "gen"]
  /\ UNCHANGED <<next, limit, widx, results, pending, want, cpc, quit, committed, outcome>>

\* generate, then lower the limit to idx+1 on a violation (CAS loop, atomic here)
WGen(w) ==
  /\ wpc[w] = "gen"
  /\ limit' = IF widx[w] \in Viol /\ widx[w] + 1 < limit THEN widx[w] + 1 ELSE limit
  /\ wpc' = [wpc EXCEPT ![w] = "send"]
  /\ UNCHANGED <<next, widx, results, pending, want, cpc, quit, committed, outcome>>

\* select { case results <- d: case <-quit: return }
WSend(w) ==
  /\ wpc[w] = "send"
  /\ \/ /\ Len(results) < Cap
        /\ results' = Append(results, widx[w])
        /\ wpc' = [wpc EXCEPT ![w] = "top"]
     \/ /\ quit
        /\ wpc' = [wpc EXCEPT ![w] = "exited"] /\ UNCHANGED results
  /\ UNCHANGED <<next, limit, widx, pending, want, cpc, quit, committed, outcome>>

CLoop ==
  /\ cpc = "loop"
  /\ IF want >= limit
       THEN cpc' = "quit" /\ outcome' = -1 /\ UNCHANGED <<results, pending, want, committed>>
       ELSE IF want \in pending
         THEN /\ pending' = pending \ {want}
              /\ want' = want + 1
              /\ committed' = committed \cup {want}
              /\ IF want \in Viol THEN cpc' = "quit" /\ outcome' = want
                                  ELSE UNCHANGED <<cpc, outcome>>
              /\ UNCHANGED results
         ELSE /\ Len(results) > 0      \* case d := <-results
              /\ pending' = pending \cup {Head(results)}
              /\ results' = Tail(results)
              /\ UNCHANGED <<want, cpc, committed, outcome>>
  /\ UNCHANGED <<next, limit, quit, wpc, widx>>

CCancel == Cancel /\ cpc = "loop" /\ cpc' = "quit" /\ outcome' = -2
           /\ UNCHANGED <<next, limit, results, pending, want, quit, wpc, widx, committed>>

CQuit == cpc = "quit" /\ quit' = TRUE /\ cpc' = "wait"
         /\ UNCHANGED <<next, limit, results, pending, want, wpc, widx, committed, outcome>>
CWait == cpc = "wait" /\ \A w \in Workers : wpc[w] = "exited" /\ cpc' = "done"
         /\ UNCHANGED <<next, limit, results, pending, want, quit, wpc, widx, committed, outcome>>
Done == cpc = "done" /\ UNCHANGED vars

\* workers with ctx cancelled return at the top of the loop (ctx.Err() != nil)
WCtx(w) == Cancel /\ outcome = -2 /\ wpc[w] = "check"
           /\ wpc' = [wpc EXCEPT ![w] = "exited"]
           /\ UNCHANGED <<next, limit, widx, results, pending, want, cpc, quit, committed, outcome>>

Worker(w) == WTop(w) \/ WCheck(w) \/ WGen(w) \/ WSend(w) \/ WCtx(w)
Committer == CLoop \/ CCancel \/ CQuit \/ CWait
Next == Committer \/ Done \/ \E w \in Workers : Worker(w)

Spec == Init /\ [][Next]_vars /\ WF_vars(Committer) /\ \A w \in Workers : WF_vars(Worker(w))

Bound == next <= Num + Cardinality(Workers)
FirstViolation == IF Viol \cap Idx = {} THEN -1 ELSE CHOOSE v \in Viol \cap Idx : \A u \in Viol \cap Idx : v <= u
\* the violation reported is the one of the lowest index (simulate.go:38-40)
LowestIndex == cpc = "done" /\ outcome # -2 => outcome = FirstViolation
\* behaviours are committed in index order, each once
InOrder == committed = 0..(want - 1)
Terminates == <>(cpc = "done" /\ \A w \in Workers : wpc[w] = "exited")
====
