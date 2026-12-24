---- MODULE R ----
EXTENDS Naturals, Integers, Sequences, FiniteSets, TLC
VARIABLE x
Init == x = 0 /\ [<<1>> EXCEPT ![5] = 2] = <<>>
Next == x' = x
====
