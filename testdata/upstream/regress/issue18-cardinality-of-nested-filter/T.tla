---- MODULE T ----
EXTENDS FiniteSets, Naturals
Keys == {"p", "q"} \X {"x", "y"}
VARIABLE on
Init == on = [k \in Keys |-> FALSE]
Next == \E k \in Keys : on' = [on EXCEPT ![k] = TRUE]
Open == {k \in Keys : on[k]}
Inv == Cardinality({k \in Open : k[1] = "p"}) <= 1
====
