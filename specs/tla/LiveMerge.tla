---- MODULE LiveMerge ----
(***************************************************************************)
(* Merging of the concurrently checked temporal properties.                *)
(*                                                                         *)
(* Models:                                                                 *)
(*   check/livepar.go:226-261  temporalParallel: one goroutine per         *)
(*                             property behind a semaphore of size workers,*)
(*                             recover -> failed, wg.Wait, first property  *)
(*                             in order that failed (and fails on recheck)*)
(*                             wins; a failed one is rechecked thawed      *)
(*   check/livepar.go:92-128   precompute: atom cells filled by a pool,    *)
(*                             unknown on any panic, read after wg.Wait    *)
(*   check/live.go:893-908     temporalViolation: sequential reference     *)
(*                                                                         *)
(* Abstractions: a property's sequential verdict is a constant; a parallel *)
(* check either returns that verdict or panics (frozen strings, or any     *)
(* error); a precomputed cell is the true value or unknown, and unknown    *)
(* cells are evaluated again in order, so a property's verdict does not    *)
(* depend on the cache: this is modelled as "parallel verdict = verdict".  *)
(***************************************************************************)
EXTENDS Naturals, Sequences

CONSTANTS Verdict, Sem   \* Verdict: sequence of "nil" / "viol"

P == Len(Verdict)
Props == 1..P

VARIABLES pc, out, held, merged

vars == <<pc, out, held, merged>>

Init == pc = [i \in Props |-> "acquire"] /\ out = [i \in Props |-> "none"]
        /\ held = 0 /\ merged = <<"none", 0>>

Acquire(i) == pc[i] = "acquire" /\ held < Sem /\ held' = held + 1
              /\ pc' = [pc EXCEPT ![i] = "run"] /\ UNCHANGED <<out, merged>>
Run(i) == pc[i] = "run"
          /\ \E r \in {Verdict[i], "failed"} : out' = [out EXCEPT ![i] = r]
          /\ held' = held - 1 /\ pc' = [pc EXCEPT ![i] = "exited"] /\ UNCHANGED merged

RECURSIVE SeqFirst(_)
SeqFirst(i) == IF i > P THEN <<"nil", 0>> ELSE IF Verdict[i] = "viol" THEN <<"viol", i>> ELSE SeqFirst(i + 1)

RECURSIVE FirstIdx(_)
FirstIdx(i) == IF i > P THEN <<"nil", 0>>
               ELSE IF out[i] = "failed" THEN IF Verdict[i] = "viol" THEN <<"viol", i>> ELSE FirstIdx(i + 1)
               ELSE IF out[i] = "viol" THEN <<"viol", i>> ELSE FirstIdx(i + 1)

Merge == \A i \in Props : pc[i] = "exited"
         /\ merged[1] = "none" /\ merged' = FirstIdx(1) /\ UNCHANGED <<pc, out, held>>
Done == merged[1] # "none" /\ UNCHANGED vars

Next == Merge \/ Done \/ \E i \in Props : Acquire(i) \/ Run(i)
Spec == Init /\ [][Next]_vars /\ WF_vars(Merge) /\ \A i \in Props : WF_vars(Acquire(i) \/ Run(i))

\* the reported property is the sequential search's (livepar.go:226-228)
SameAsSequential == merged[1] # "none" =>
  IF SeqFirst(1)[1] = "nil" THEN merged[1] = "nil" ELSE merged = SeqFirst(1)
SemOK == held <= Sem
Terminates == <>(merged[1] # "none")
====
