---- MODULE T ----
EXTENDS Naturals
VARIABLES a, y
F == {row \in {1, 2} \X {3} : a}
Init == /\ a \in {TRUE, FALSE}
        /\ y = F
Next == UNCHANGED <<a, y>>
====
