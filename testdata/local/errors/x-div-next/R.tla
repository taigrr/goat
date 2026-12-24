---- MODULE R ----
EXTENDS Naturals
VARIABLE x
Init == x = 0
Next == x' = 1 \div 0
Inv == x \div 0 = 1
====
