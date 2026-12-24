---- MODULE R ----
EXTENDS Naturals
VARIABLE x
Init == x = <<1>>[3]
Next == x' = x
Inv == <<1>>[3] = 1
====
