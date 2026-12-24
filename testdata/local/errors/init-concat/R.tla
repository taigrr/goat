---- MODULE R ----
EXTENDS Naturals, Integers, Sequences, FiniteSets, TLC
VARIABLE x
Init == x = 0 /\ (1 \o <<2>>) = <<>>
Next == x' = x
====
