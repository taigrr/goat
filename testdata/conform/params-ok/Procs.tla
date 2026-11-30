---- MODULE Procs ----
CONSTANT Procs
VARIABLE pc
Init == pc = [p \in Procs |-> "idle"]
Start(p) == pc[p] = "idle" /\ pc' = [pc EXCEPT ![p] = "busy"]
Stop(p) == pc[p] = "busy" /\ pc' = [pc EXCEPT ![p] = "idle"]
Next == \E p \in Procs : Start(p) \/ Stop(p)
====
