---- MODULE Bounded ----
EXTENDS Naturals
VARIABLE n
Init == n = 0
Next == n' = n + 1
Small == n < 5
Low == n < 5
====
