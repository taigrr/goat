---- MODULE R ----
EXTENDS Naturals, Integers, Sequences, FiniteSets, TLC
VARIABLE x
Init == x = 0 /\ SubSeq(<<1>>, 1, 3) = <<>>
Next == x' = x
====
