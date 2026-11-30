---- MODULE T ----
EXTENDS Naturals, FiniteSets
VARIABLES n, y
Init == n = 0 /\ y = {}
Next == \E d \in 1..2 : /\ n < 4 /\ n' = n + d
        /\ y' = {p \in (1..6) \X (0..1) : p[1] <= n'}
Inv == Cardinality(y) = 2 * n
====
