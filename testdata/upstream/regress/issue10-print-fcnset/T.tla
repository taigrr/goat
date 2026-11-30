---- MODULE T ----
EXTENDS TLC, FiniteSets, Naturals
VARIABLE b

R == {f \in [{0} -> {0}] : b}
Id(x) == x
Init == b = FALSE
Next == b' = TRUE
Inv == Print(0, R = {})
====
