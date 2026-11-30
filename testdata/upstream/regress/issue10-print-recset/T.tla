---- MODULE T ----
EXTENDS TLC, FiniteSets, Naturals
VARIABLE b

R == {r \in [a : {0}] : b}
Id(x) == x
Init == b = FALSE
Next == b' = TRUE
Inv == Print(0, R = {})
====
