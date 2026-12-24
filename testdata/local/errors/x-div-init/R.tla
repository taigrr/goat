---- MODULE R ----
EXTENDS Naturals
VARIABLE x
Init == x = 1 \div 0
Next == x' = x
Inv == x \div 0 = 1
====
