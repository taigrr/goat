---- MODULE Stuck ----
EXTENDS Naturals
VARIABLES x, y
Init == x \in {0, 1} /\ y = 0
Up == x < 3 /\ x' = x + 1 /\ y' = y
Side == y < 2 /\ y' = y + 1 /\ x' = x
Next == Up \/ Side
====
