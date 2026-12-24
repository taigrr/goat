---- MODULE R ----
EXTENDS Naturals, Integers, Sequences, FiniteSets, TLC
VARIABLE x
ASSUME [<<1>> EXCEPT ![5] = 2] = <<>>
====
