---- MODULE R ----
EXTENDS Naturals
VARIABLE x
Init == x = 0
Next == x' = <<1>>[3]
Inv == <<1>>[3] = 1
====
