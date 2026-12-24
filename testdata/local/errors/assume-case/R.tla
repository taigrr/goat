---- MODULE R ----
EXTENDS Naturals, Integers, Sequences, FiniteSets, TLC
VARIABLE x
ASSUME (CASE FALSE -> 1) = 1
====
