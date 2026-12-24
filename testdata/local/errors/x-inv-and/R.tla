---- MODULE R ----
EXTENDS Naturals
VARIABLE x
Init == x = 0
Next == x' = x
Inv == x = 0 /\ 4
====
