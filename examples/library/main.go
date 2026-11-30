// Command library shows the everystate-go library API: check a specification given as text and
// print the counterexample.
package main

import (
	"context"
	"fmt"
	"log"

	everystate "github.com/taigrr/everystate-go"
)

const spec = `---- MODULE Transfer ----
EXTENDS Naturals
VARIABLES alice, bob, pc
Init == alice = 10 /\ bob = 0 /\ pc = "start"
Withdraw == pc = "start" /\ alice' = alice - 5 /\ pc' = "deposit" /\ UNCHANGED bob
Deposit == pc = "deposit" /\ bob' = bob + 5 /\ pc' = "done" /\ UNCHANGED alice
Next == Withdraw \/ Deposit
\* the money is conserved at every step (it is not: it is in flight between the two steps)
Conserved == alice + bob = 10
====`

const cfg = "INIT Init\nNEXT Next\nINVARIANT Conserved\nCHECK_DEADLOCK FALSE\n"

func main() {
	res, err := everystate.CheckSource(context.Background(), everystate.Source{Module: spec, Config: cfg},
		everystate.Options{Workers: 4})
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("status %s (%s), %d distinct states\n", res.Status, res.Name, res.Distinct)
	for i, st := range res.Trace {
		fmt.Printf("%d %-10s alice=%s bob=%s pc=%s\n", i+1, st.Action, st.State["alice"], st.State["bob"], st.State["pc"])
	}
}
