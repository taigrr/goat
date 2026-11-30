---- MODULE T ----
EXTENDS Naturals
VARIABLES a, y
Init == /\ a = TRUE
        /\ y = {row \in {1, 2} \X {3} : a}
Next == UNCHANGED <<a, y>>
====
