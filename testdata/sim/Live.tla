---- MODULE Live ----
EXTENDS Naturals
VARIABLES n, m
Init == n = 0 /\ m \in {0, 1}
Inc == n' = (n + 1) % 3 /\ m' = m
Flip == n = 2 /\ m' = 1 - m /\ n' = n
Next == Inc \/ Flip
Spec == Init /\ [][Next]_<<n, m>> /\ WF_<<n, m>>(Next)
Stable == <>[](m = 1)
Returns == []<>(n = 2)
====
