---- MODULE T ----
EXTENDS Naturals
VARIABLES a, y
Init == /\ a \in {TRUE, FALSE}
        /\ y = <<[f |-> {row \in {1, 2} \X {3} : a}], {{s \in SUBSET {1} : a}}>>
Next == UNCHANGED <<a, y>>
====
