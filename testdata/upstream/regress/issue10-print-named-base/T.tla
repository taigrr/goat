---- MODULE T ----
EXTENDS TLC, FiniteSets, Naturals
VARIABLE b
S == {0} \X {0}
R == {k \in S : b}
Id(x) == x
Init == b = FALSE
Next == b' = TRUE
Inv == Print(0, R = {})
====
