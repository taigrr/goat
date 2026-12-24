---- MODULE R ----
EXTENDS Naturals, Integers, Sequences, FiniteSets, TLC
VARIABLE x
Init == x = 0 /\ PrintT(1) = 1
Next == x' = x
====
