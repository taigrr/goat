---- MODULE T ----
EXTENDS Naturals, FiniteSets
VARIABLES n, y
Init == n = 0 /\ y = {}
Next == LET S == {p \in (0..3) \X (0..1) : p[1] < n'} IN /\ n < 3 /\ n' = n + 1 /\ y' = S \cup y
Live == {p \in (0..3) \X (0..1) : p[1] < n}
Inv == y = Live /\ Cardinality(Live) = 2 * n
====
