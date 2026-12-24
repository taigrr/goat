---- MODULE R ----
EXTENDS Naturals, Integers, Sequences, FiniteSets, TLC
VARIABLE x
Init == x = 0 /\ [i \in {1} |-> i][2] = 1
Next == x' = x
====
