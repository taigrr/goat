---- MODULE ActionName ----
EXTENDS Naturals
VARIABLE n
Run(update) == n < 2 /\ n' = n + 1
RunWithUpdate == Run(TRUE)
Next == RunWithUpdate
Init == n = 0
Small == n < 1
====
