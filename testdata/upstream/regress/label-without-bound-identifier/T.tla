---- MODULE T ----
EXTENDS Naturals
VARIABLE b
F == \A i \in {1} : lab:: i = 1
Init == b = F!lab
Next == UNCHANGED b
====
