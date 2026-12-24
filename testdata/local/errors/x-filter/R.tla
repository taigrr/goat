---- MODULE R ----
EXTENDS Naturals
VARIABLE x
Init == x = 0
Next == x' = x
Inv == {y \in {1} : 4} = {}
====
