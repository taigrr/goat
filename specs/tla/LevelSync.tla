---- MODULE LevelSync ----
(***************************************************************************)
(* Level-synchronous parallel BFS of goat (the default search with more    *)
(* than one worker and no temporal properties).                            *)
(*                                                                         *)
(* Models:                                                                 *)
(*   check/level.go:23-26    claimKey (parent position, successor index)   *)
(*   check/level.go:30-83    minSet.claim: keep the smallest key           *)
(*   check/par.go:240-258    expand: known = !claim(...); the invariant    *)
(*                           verdict is computed only when not known       *)
(*   check/level.go:95-292   runLevels: ctx/limit check per level, phase 1 *)
(*                           (expand+claim, wg barrier), phase 2 (winners: *)
(*                           get(fp) == own key; first event), phase 3/4   *)
(*                           (number winners up to the first event)        *)
(*   fix: MaxStates checked per parent in the statistics loop      *)
(*   check/level.go:295-353  levelEvent: replay of the stopping parent,    *)
(*                           states after the event dropped                *)
(*   check/check.go:63-67, 466-484  checkLimit and the sequential search   *)
(*                                  (the reference)                        *)
(*                                                                         *)
(* Abstractions: fixed 6-node graph; fingerprints are states; workers      *)
(* claim one parent at a time (the code claims chunks of 32, so this       *)
(* stands for frontiers larger than 32); phases 2-4 are one atomic step    *)
(* each (they only read the claims, stable after the barrier); level      *)
(* fallback, constraints, implied actions and deadlock are left out.       *)
(***************************************************************************)
EXTENDS Naturals, Sequences, FiniteSets

CONSTANTS Workers, Bad, MaxStates

States == 1..6
SuccSeq == [s \in States |->
              CASE s = 1 -> <<2, 3, 4>>
                [] s = 2 -> <<5>>
                [] s = 3 -> <<5, 6>>
                [] s = 4 -> <<6>>
                [] s = 5 -> <<>>
                [] s = 6 -> <<>>]
MaxSucc == 3
Range(f) == {f[i] : i \in DOMAIN f}

\* ---- the sequential search: <<status, state, distinct>> ----
RECURSIVE Proc(_, _, _)
Proc(qq, ss, k) ==
  IF k > Len(ss) THEN [q |-> qq, stop |-> <<"none", 0, 0>>]
  ELSE IF ss[k] \in Range(qq) THEN Proc(qq, ss, k + 1)
  ELSE IF ss[k] \in Bad THEN [q |-> Append(qq, ss[k]), stop |-> <<"invariant", ss[k], Len(qq) + 1>>]
  ELSE Proc(Append(qq, ss[k]), ss, k + 1)

RECURSIVE SeqRun(_, _)
SeqRun(qq, p) ==
  IF p > Len(qq) THEN <<"ok", 0, Len(qq)>>
  ELSE IF MaxStates > 0 /\ Len(qq) >= MaxStates THEN <<"state-limit", 0, Len(qq)>>
  ELSE LET R == Proc(qq, SuccSeq[qq[p]], 1) IN
       IF R.stop[1] # "none" THEN R.stop ELSE SeqRun(R.q, p + 1)

SeqResult == SeqRun(<<1>>, 1)

NoClaim == 1000
Key(p, k) == lvl * 100 + p * 10 + k   \* level in the high digits; above committedKey = 0
Pos == 1..Cardinality(States)

VARIABLES
  states,   \* committed states in numbering order
  fs,       \* index in states of the first parent of the current level
  fe,       \* index of the last parent of the current level
  claim,    \* minSet: state -> smallest key (0: committed before the search)
  phase,
  nextP,    \* next parent position to claim (1-based within the level)
  wpc, wp, wk,
  exp,      \* parent position -> successor index -> [known, inv, done]
  result,
  lvl,      \* level of the parents
  badVerdict

vars == <<states, fs, fe, claim, phase, nextP, wpc, wp, wk, exp, result, lvl, badVerdict>>

NoCell == [known |-> FALSE, inv |-> FALSE, done |-> FALSE]
EmptyExp == [p \in Pos |-> [k \in 1..MaxSucc |-> NoCell]]

Init ==
  /\ states = <<1>> /\ fs = 1 /\ fe = 1
  /\ claim = [s \in States |-> IF s = 1 THEN 0 ELSE NoClaim]
  /\ phase = "start" /\ nextP = 1
  /\ wpc = [w \in Workers |-> "idle"] /\ wp = [w \in Workers |-> 0] /\ wk = [w \in Workers |-> 0]
  /\ exp = EmptyExp
  /\ result = <<"none", 0, 0>>
  /\ lvl = 1
  /\ badVerdict = FALSE

Parent(p) == states[fs + p - 1]
NPar == fe - fs + 1

LevelStart ==
  /\ phase = "start"
  /\ IF fs > fe THEN result' = <<"ok", 0, Len(states)>> /\ phase' = "done"
     ELSE IF MaxStates > 0 /\ Len(states) >= MaxStates
       THEN result' = <<"state-limit", 0, Len(states)>> /\ phase' = "done"
       ELSE phase' = "p1" /\ UNCHANGED result
  /\ nextP' = 1 /\ exp' = EmptyExp
  /\ UNCHANGED <<states, fs, fe, claim, wpc, wp, wk, lvl, badVerdict>>

\* phase 1 workers
WClaimParent(w) ==
  /\ phase = "p1" /\ wpc[w] = "idle"
  /\ IF nextP > NPar
       THEN wpc' = [wpc EXCEPT ![w] = "exited"] /\ UNCHANGED <<nextP, wp, wk>>
       ELSE /\ wp' = [wp EXCEPT ![w] = nextP] /\ wk' = [wk EXCEPT ![w] = 1]
            /\ nextP' = nextP + 1 /\ wpc' = [wpc EXCEPT ![w] = "expand"]
  /\ UNCHANGED <<states, fs, fe, claim, phase, exp, result, lvl, badVerdict>>

WSucc(w) ==
  /\ phase = "p1" /\ wpc[w] = "expand"
  /\ LET p == wp[w] k == wk[w] ss == SuccSeq[Parent(p)] IN
     IF k > Len(ss)
       THEN wpc' = [wpc EXCEPT ![w] = "idle"] /\ UNCHANGED <<claim, exp, wk>>
       ELSE LET s == ss[k] win == Key(p, k) < claim[s] IN
            /\ claim' = IF win THEN [claim EXCEPT ![s] = Key(p, k)] ELSE claim
            /\ exp' = [exp EXCEPT ![p][k] = [known |-> ~win, inv |-> win /\ s \in Bad, done |-> TRUE]]
            /\ wk' = [wk EXCEPT ![w] = k + 1]
            /\ UNCHANGED wpc
  /\ UNCHANGED <<states, fs, fe, phase, nextP, wp, result, lvl, badVerdict>>

\* wg.Wait, then phases 2-4 and the statistics loop
Winners(p) == LET ss == SuccSeq[Parent(p)] IN
              SelectSeq([k \in 1..Len(ss) |-> k], LAMBDA k : claim[ss[k]] = Key(p, k))
EventAt(p) == LET ss == SuccSeq[Parent(p)] W == Winners(p) IN
              {i \in 1..Len(W) : exp[p][W[i]].inv}
HasEvent(p) == EventAt(p) # {}
Unverdicted == \E p \in 1..NPar : \E i \in 1..Len(Winners(p)) : exp[p][Winners(p)[i]].known

RECURSIVE Commit(_, _, _)
\* commit the winners of parents p..last; at the stopping parent only up to the event
Commit(st, p, last) ==
  IF p > last THEN st
  ELSE LET ss == SuccSeq[Parent(p)] W == Winners(p)
           upto == IF HasEvent(p) THEN CHOOSE i \in EventAt(p) : \A j \in EventAt(p) : i <= j ELSE Len(W)
       IN Commit(st \o [i \in 1..upto |-> ss[W[i]]], p + 1, last)

LevelEnd ==
  /\ phase = "p1" /\ \A w \in Workers : wpc[w] = "exited"
  /\ badVerdict' = (badVerdict \/ Unverdicted)
  /\ LET evs == {p \in 1..NPar : HasEvent(p)}
         stopAt == IF evs = {} THEN 0 ELSE CHOOSE p \in evs : \A r \in evs : p <= r
         lims == {p \in 1..NPar : MaxStates > 0 /\ Len(Commit(states, 1, p - 1)) >= MaxStates}
         limAt == IF lims = {} THEN 0 ELSE CHOOSE p \in lims : \A r \in lims : p <= r
         isLim == limAt # 0 /\ (stopAt = 0 \/ limAt <= stopAt)
         last == IF isLim THEN limAt - 1 ELSE IF stopAt = 0 THEN NPar ELSE stopAt
         st == Commit(states, 1, last) IN
     /\ states' = st
     /\ IF isLim
          THEN result' = <<"state-limit", 0, Len(st)>> /\ phase' = "done"
               /\ UNCHANGED <<fs, fe, lvl>>
        ELSE IF stopAt # 0
          THEN result' = <<"invariant", st[Len(st)], Len(st)>> /\ phase' = "done"
               /\ UNCHANGED <<fs, fe, lvl>>
          ELSE fs' = fe + 1 /\ fe' = Len(st) /\ phase' = "start" /\ lvl' = lvl + 1 /\ UNCHANGED result
  /\ wpc' = [w \in Workers |-> "idle"]
  /\ UNCHANGED <<claim, nextP, wp, wk, exp>>

Done == phase = "done" /\ UNCHANGED vars

Next == LevelStart \/ LevelEnd \/ Done \/ \E w \in Workers : WClaimParent(w) \/ WSucc(w)

Spec == Init /\ [][Next]_vars /\ WF_vars(LevelStart \/ LevelEnd)
        /\ \A w \in Workers : WF_vars(WClaimParent(w) \/ WSucc(w))

\* the numbering is a permutation-free copy of the sequential numbering: no duplicates
NoDuplicates == \A i, j \in DOMAIN states : i # j => states[i] # states[j]
\* every new state carries its invariant verdict
VerdictAvailable == ~badVerdict
\* the result (status, state, distinct count) is the sequential one (check/level.go:16-19)
SameAsSequential == phase = "done" => result = SeqResult
\* weaker: same status
SameStatus == phase = "done" => result[1] = SeqResult[1]

Terminates == <>(phase = "done")
====
