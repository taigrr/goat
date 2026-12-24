---- MODULE R ----
EXTENDS Naturals, Integers, Sequences, FiniteSets, TLC
VARIABLE x
Init == x = 0 /\ {y : y \in 3} = {}
Next == x' = x
====
