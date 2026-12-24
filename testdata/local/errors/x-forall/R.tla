---- MODULE R ----
EXTENDS Naturals
VARIABLE x
Init == x = 0
Next == x' = x
Inv == \A y \in {1} : 4
====
