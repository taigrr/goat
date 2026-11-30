---- MODULE T ----
EXTENDS Naturals
VARIABLE b
F == <<1, 2>>
Init == b = F!3
Next == UNCHANGED b
====
