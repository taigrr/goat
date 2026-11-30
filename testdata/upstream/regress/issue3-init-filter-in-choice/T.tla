---- MODULE T ----
EXTENDS Naturals
VARIABLES a, y
Init == /\ a \in {TRUE, FALSE}
        /\ y \in {{row \in {1, 2} \X {3} : a}, {}}
Next == UNCHANGED <<a, y>>
====
