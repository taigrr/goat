---- MODULE R ----
EXTENDS Naturals
VARIABLE x
Init == x = 0
Next == IF 4 THEN x' = x ELSE x' = 1
====
