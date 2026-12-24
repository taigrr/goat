---- MODULE R ----
EXTENDS Naturals, Integers, Sequences, FiniteSets, TLC
VARIABLE x
ASSUME SubSeq(<<1>>, 1, 3) = <<>>
====
