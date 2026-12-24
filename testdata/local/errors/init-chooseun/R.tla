---- MODULE R ----
EXTENDS Naturals, Integers, Sequences, FiniteSets, TLC
VARIABLE x
Init == x = 0 /\ (CHOOSE y \in Nat : y < 0) = 1
Next == x' = x
====
