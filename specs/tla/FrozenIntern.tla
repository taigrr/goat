---- MODULE FrozenIntern ----
(***************************************************************************)
(* The global "frozen" flag of the string intern table and who may evaluate*)
(* while it is set, in the committer-based parallel search.                *)
(*                                                                         *)
(* Models:                                                                 *)
(*   tla/value/value.go:98-118, 474-481  Intern panics ErrNewString when   *)
(*                                       frozen; SetFrozen                 *)
(*   check/par.go:348-368   runParallel: SetFrozen(true), deferred thaw    *)
(*   check/par.go:188-208   expand recovers ErrNewString -> fallback       *)
(*   check/par.go:456-462   expandHere thaws under evalMu.Lock             *)
(*   check/live.go:910-930  expandedState: periodic (partial) liveness on  *)
(*                          the committer, no recover                      *)
(*   check/live.go:863-908, check/livepar.go:226-261  finish ->            *)
(*                          temporalParallel freezes, recovers, thaws      *)
(*   check/check.go:295-306 Check re-panics anything that is not errStop   *)
(*                                                                         *)
(* Abstractions: one worker; "needs a new string" is a nondeterministic    *)
(* property of each evaluation; evalMu is reduced to "the worker is not    *)
(* evaluating while the committer holds it".                               *)
(***************************************************************************)
EXTENDS Naturals

CONSTANTS Live  \* the spec has temporal properties (c.live)

VARIABLES frozen, cpc, wpc, crashed, partialDone

vars == <<frozen, cpc, wpc, crashed, partialDone>>

Init == frozen = FALSE /\ cpc = "start" /\ wpc = "idle" /\ crashed = FALSE /\ partialDone = FALSE

Start == cpc = "start" /\ frozen' = TRUE /\ cpc' = "search"
         /\ UNCHANGED <<wpc, crashed, partialDone>>

\* a worker expands; ErrNewString is recovered as a fallback
WExpand == cpc \in {"search", "partial"} /\ wpc = "idle"
           /\ \E new \in BOOLEAN : wpc' = (IF new /\ frozen THEN "fallback" ELSE "idle")
           /\ UNCHANGED <<frozen, cpc, crashed, partialDone>>

\* the committer replays a fallback with the worker paused and strings thawed
Fallback == cpc = "search" /\ wpc = "fallback"
            /\ wpc' = "idle" /\ UNCHANGED <<frozen, cpc, crashed, partialDone>>

\* expandedState at qhead == nextLive: temporal atoms evaluated on the committer
Partial == Live /\ cpc = "search" /\ ~partialDone
           /\ cpc' = "partial" /\ partialDone' = TRUE
           /\ UNCHANGED <<frozen, wpc, crashed>>
\* fix/parallel-soundness: c.exclusive pauses the workers (evalMu.Lock) and thaws strings
PartialLock == cpc = "partial" /\ wpc = "idle" /\ frozen' = FALSE /\ cpc' = "partialeval"
               /\ UNCHANGED <<wpc, crashed, partialDone>>
PartialEval == cpc = "partialeval"
               /\ \E new \in BOOLEAN :
                    /\ crashed' = (new /\ frozen)
                    /\ cpc' = (IF new /\ frozen THEN "crashed" ELSE "search")
               /\ frozen' = TRUE
               /\ UNCHANGED <<wpc, partialDone>>

\* queue exhausted: finish(); temporalParallel recovers panics and reruns thawed
Finish == cpc = "search" /\ wpc = "idle"
          /\ cpc' = "finish" /\ UNCHANGED <<frozen, wpc, crashed, partialDone>>
Thaw == cpc = "finish" /\ frozen' = FALSE /\ cpc' = "done"
        /\ UNCHANGED <<wpc, crashed, partialDone>>

Next == Start \/ WExpand \/ Fallback \/ Partial \/ PartialLock \/ PartialEval \/ Finish \/ Thaw

Spec == Init /\ [][Next]_vars

\* an ErrNewString never escapes: every frozen evaluation is behind a recover
NoEscapedErrNewString == ~crashed
====
