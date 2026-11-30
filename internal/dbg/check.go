package main

import (
	"context"
	"fmt"

	"github.com/taigrr/everystate-go/check"
	"github.com/taigrr/everystate-go/tla/eval"
	"github.com/taigrr/everystate-go/tla/value"
)

func runCheck(s *eval.Spec) {
	r, _ := check.Check(context.Background(), s, check.Options{})
	fmt.Println(r.Status, r.Where, r.Message)
	for _, st := range r.Trace {
		for i, v := range st.State {
			fmt.Print(s.Vars[i], "=", value.String(v), " ")
		}
		fmt.Println()
	}
}
