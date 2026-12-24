---- MODULE R ----
EXTENDS Naturals, Integers, Sequences, FiniteSets, TLC
VARIABLE x
ASSUME (CHOOSE y \in Nat : y < 0) = 1
====
