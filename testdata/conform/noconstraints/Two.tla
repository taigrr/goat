---- MODULE Two ----
EXTENDS Naturals
VARIABLES x, y
Init == x = 0 /\ y = 0
IncX == x < 3 /\ x' = x + 1 /\ y' = y
IncY == y < 3 /\ y' = y + 1 /\ x' = x
Next == IncX \/ IncY
Bound == x < 2
YSmall == y < 2
SumSmall == x + y < 3
====
