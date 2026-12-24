---- MODULE R ----
EXTENDS Naturals, Integers, Sequences, FiniteSets, TLC
VARIABLE x
Init == x = 0 /\ {y \in 3 : TRUE} = {}
Next == x' = x
====
