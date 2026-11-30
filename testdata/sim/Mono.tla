---- MODULE Mono ----
EXTENDS Naturals
VARIABLE n
Init == n = 0
Step == n' = (n + 1) % 4
Idle == n' = n
Next == Step \/ Idle
Spec == Init /\ [][Next]_n
Mono == [][n' >= n]_n
====
