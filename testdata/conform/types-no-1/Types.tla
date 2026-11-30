---- MODULE Types ----
EXTENDS Naturals, Sequences
CONSTANTS a, b
VARIABLES n, flag, str, mv, seq, set, rec, fn, ifn, nested, recs, empty, none
vars == <<n, flag, str, mv, seq, set, rec, fn, ifn, nested, recs, empty, none>>
Init == /\ n = 1 /\ flag = TRUE /\ str = "hi" /\ mv = a
        /\ seq = <<1, 2, 3>> /\ set = {3, 1, 2}
        /\ rec = [x |-> 1, y |-> "s"]
        /\ fn = [p \in {a, b} |-> IF p = a THEN 0 ELSE 1]
        /\ ifn = [i \in {3, 5} |-> i * 2]
        /\ nested = [q |-> <<{a}, {}>>, m |-> [p \in {a, b} |-> {<<1, "x">>}]]
        /\ recs = {[k |-> 1, j |-> 1], [k |-> 1, j |-> 2]}
        /\ empty = <<>> /\ none = {}
Next == UNCHANGED vars
====
