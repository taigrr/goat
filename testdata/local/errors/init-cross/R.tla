---- MODULE R ----
EXTENDS Naturals, Integers, Sequences, FiniteSets, TLC
VARIABLE x
Init == x = 0 /\ (1 \X {1}) = {}
Next == x' = x
====
