---- MODULE R ----
EXTENDS Naturals, Integers, Sequences, FiniteSets, TLC
VARIABLE x
Init == x = 0
Next == x' = x
Inv == (CHOOSE y \in Nat : y < 0) = 1
====
