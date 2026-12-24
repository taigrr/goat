---- MODULE R ----
EXTENDS Naturals, Integers, Sequences, FiniteSets, TLC
VARIABLE x
Init == x = 0 /\ IF 4 THEN TRUE ELSE FALSE
Next == x' = x
====
