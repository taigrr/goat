---- MODULE T ----
EXTENDS Naturals, FiniteSets
VARIABLES n, y
Init == n = 0 /\ y = {}
Next == /\ n < 3 /\ n' = n + 1
        /\ y' = {p \in (0..3) \X (0..1) : p[1] <= n}
Inv == Cardinality(y) = 2 * n
====
