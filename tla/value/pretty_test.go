package value

import (
	"math/rand"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
)

func randValue(r *rand.Rand, depth int) Value {
	k := r.Intn(10)
	if depth <= 0 {
		k = r.Intn(3)
	}
	switch k {
	case 0:
		return Int(r.Intn(2000) - 10)
	case 1:
		return Intern(strings.Repeat(string(rune('a'+r.Intn(26))), 1+r.Intn(12)))
	case 2:
		return Bool(r.Intn(2) == 0)
	case 3, 4:
		n := r.Intn(14)
		es := make([]Value, n)
		for i := range es {
			es[i] = randValue(r, depth-1)
		}
		return &Tuple{Elems: es}
	case 5, 6:
		n := r.Intn(12)
		es := make([]Value, n)
		for i := range es {
			es[i] = Int(r.Intn(100000))
			if r.Intn(3) == 0 {
				es[i] = &Tuple{Elems: []Value{Int(i), randValue(r, depth-1)}}
			}
		}
		// keep kinds homogeneous so the set can be normalized
		allInt := true
		for _, e := range es {
			if _, ok := e.(Int); !ok {
				allInt = false
			}
		}
		if !allInt {
			for i := range es {
				if _, ok := es[i].(Int); ok {
					es[i] = &Tuple{Elems: []Value{es[i]}}
				}
			}
		}
		return NewSet(es)
	case 7, 8:
		n := 1 + r.Intn(6)
		names := make([]Str, 0, n)
		vals := make([]Value, 0, n)
		seen := map[string]bool{}
		for i := 0; i < n; i++ {
			nm := strings.Repeat(string(rune('a'+r.Intn(8))), 1+r.Intn(6))
			if seen[nm] {
				continue
			}
			seen[nm] = true
			names = append(names, Intern(nm))
			vals = append(vals, randValue(r, depth-1))
		}
		return MakeRecord(names, vals)
	default:
		n := 1 + r.Intn(6)
		keys := make([]Value, 0, n)
		vals := make([]Value, 0, n)
		for i := 0; i < n; i++ {
			keys = append(keys, Int(i*7+3))
			vals = append(vals, randValue(r, depth-1))
		}
		return MakeFunc(keys, vals)
	}
}

// TestPrettyOracle compares Pretty with everystate's --ppr (set EVERYSTATE_ORACLE).
func TestPrettyOracle(t *testing.T) {
	bin := os.Getenv("EVERYSTATE_ORACLE")
	if bin == "" {
		t.Skip("EVERYSTATE_ORACLE not set")
	}
	n, _ := strconv.Atoi(os.Getenv("PPR_N"))
	if n == 0 {
		n = 300
	}
	r := rand.New(rand.NewSource(1))
	fails := 0
	for i := 0; i < n && fails < 5; i++ {
		v := randValue(r, 4)
		w := 80
		if os.Getenv("PPR_W") != "" && i%4 == 1 {
			w = 20 + r.Intn(60)
		}
		cmd := exec.Command(bin, "--ppr", strconv.Itoa(w))
		cmd.Stdin = strings.NewReader(String(v))
		out, err := cmd.Output()
		if err != nil {
			t.Fatal(err)
		}
		if got := Pretty(v, w); got != string(out) {
			fails++
			t.Errorf("width %d %s\nwant:\n%s\ngot:\n%s", w, String(v), out, got)
		}
	}
}
