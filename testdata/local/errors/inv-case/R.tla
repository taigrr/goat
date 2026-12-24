---- MODULE R ----
EXTENDS Naturals, Integers, Sequences, FiniteSets, TLC
VARIABLE x
Init == x = 0
Next == x' = x
Inv == (CASE FALSE -> 1) = 1
====
