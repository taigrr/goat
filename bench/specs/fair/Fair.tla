---- MODULE Fair ----
EXTENDS Naturals
CONSTANTS N, M
VARIABLES c
Procs == 1..N
Init == c = [p \in Procs |-> 0]
Step(p) == c' = [c EXCEPT ![p] = (@ + 1) % M]
Reset(p) == c[p] = M - 1 /\ c' = [c EXCEPT ![p] = 0]
Next == \E p \in Procs : Step(p) \/ Reset(p)
Spec == Init /\ [][Next]_c /\ \A p \in Procs : WF_c(Step(p))
Live1 == \A p \in Procs : []<>(c[p] = 0)
Live2 == \A p \in Procs : <>(c[p] = M - 1)
Live3 == []<>(\A p \in Procs : c[p] = 0)
====
