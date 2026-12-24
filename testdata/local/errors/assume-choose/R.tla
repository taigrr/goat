---- MODULE R ----
EXTENDS Naturals, Integers, Sequences, FiniteSets, TLC
VARIABLE x
ASSUME (CHOOSE y \in {} : TRUE) = 1
====
