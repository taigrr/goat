package main

import (
	"fmt"
	"os"

	"github.com/taigrr/everystate-go/tla/eval"
	"github.com/taigrr/everystate-go/tla/value"
)

func main() {
	cfg, _ := os.ReadFile(os.Args[2])
	s, err := eval.Load(os.Args[1], string(cfg))
	if err != nil {
		fmt.Println(err)
		return
	}
	if os.Getenv("CHECK") != "" {
		runCheck(s)
		return
	}
	var init []value.Value
	s.InitStates(&eval.Worker{}, func(st []value.Value) bool { init = st; return false })
	if len(os.Args) > 3 {
		for _, a := range s.Actions {
			if a.Name == os.Args[3] {
				s.Successors(&eval.Worker{}, a, init, func(next []value.Value) bool { init = next; return false })
			}
		}
	}
	for _, a := range s.Actions {
		n := 0
		func() {
			defer func() {
				if r := recover(); r != nil {
					fmt.Println("  panic:", r)
				}
			}()
			s.Successors(&eval.Worker{}, a, init, func(next []value.Value) bool { n++; return true })
		}()
		fmt.Println(a.Location(), n)
	}
}
