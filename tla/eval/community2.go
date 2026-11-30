package eval

import (
	"bufio"
	"math"
	"os"
	"regexp"
	"strconv"
	"strings"

	"github.com/taigrr/everystate-go/tla/value"
)

func strArg(v value.Value, i int, op string) string {
	s, ok := v.(value.Str)
	if !ok {
		value.Fail("The %s argument of %s should be a string, but instead it is:\n%s", ordinals[i], op, value.String(v))
	}
	return s.Text()
}

var formatRef = regexp.MustCompile(`%(\d+)\$s`)

// csvFormat implements the %n$s references of Java's String.format used by CSVWrite.
func csvFormat(tmpl string, vals []value.Value) string {
	return formatRef.ReplaceAllStringFunc(tmpl, func(m string) string {
		n, _ := strconv.Atoi(formatRef.FindStringSubmatch(m)[1])
		if n >= 1 && n <= len(vals) {
			return value.String(vals[n-1])
		}
		return m
	})
}

// chi2Survival is P(X >= x) for a chi-squared distribution with k degrees of freedom.
func chi2Survival(x float64, k int) float64 {
	if x <= 0 {
		return 1
	}
	a := float64(k) / 2
	return 1 - regGammaP(a, x/2)
}

// regGammaP is the regularized lower incomplete gamma function.
func regGammaP(a, x float64) float64 {
	if x < a+1 {
		sum, term := 1/a, 1/a
		for n := 1; n < 1000; n++ {
			term *= x / (a + float64(n))
			sum += term
			if math.Abs(term) < math.Abs(sum)*1e-15 {
				break
			}
		}
		lg, _ := math.Lgamma(a)
		return sum * math.Exp(-x+a*math.Log(x)-lg)
	}
	// continued fraction for Q
	lg, _ := math.Lgamma(a)
	b := x + 1 - a
	c := 1 / 1e-300
	d := 1 / b
	h := d
	for i := 1; i < 1000; i++ {
		an := -float64(i) * (float64(i) - a)
		b += 2
		d = an*d + b
		if math.Abs(d) < 1e-300 {
			d = 1e-300
		}
		c = b + an/c
		if math.Abs(c) < 1e-300 {
			c = 1e-300
		}
		d = 1 / d
		del := d * c
		h *= del
		if math.Abs(del-1) < 1e-15 {
			break
		}
	}
	return 1 - math.Exp(-x+a*math.Log(x)-lg)*h
}

func init() {
	override("CSV", "CSVWrite", builtin{arity: 3, fn: func(c *Ctx, env *Env, args []Node) value.Value {
		tmpl := strArg(eval(args[0], env, c), 0, "CSVWrite")
		vals := argSeq(eval(args[1], env, c), 1, "CSVWrite")
		file := strArg(eval(args[2], env, c), 2, "CSVWrite")
		f, err := os.OpenFile(file, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
		if err != nil {
			value.Fail("%v", err)
		}
		defer f.Close()
		f.WriteString(csvFormat(tmpl, vals) + "\n")
		return value.Bool(true)
	}})
	override("CSV", "CSVRecords", fn1(func(_ *Ctx, f value.Value) value.Value {
		b, err := os.ReadFile(strArg(f, 0, "CSVRecords"))
		if err != nil {
			return value.Int(0)
		}
		n := 0
		for _, l := range strings.Split(string(b), "\n") {
			if l != "" {
				n++
			}
		}
		return value.Int(n)
	}))
	override("CSV", "CSVRead", builtin{arity: 3, fn: func(c *Ctx, env *Env, args []Node) value.Value {
		cols := argSeq(eval(args[0], env, c), 0, "CSVRead")
		delim := strArg(eval(args[1], env, c), 1, "CSVRead")
		file := strArg(eval(args[2], env, c), 2, "CSVRead")
		fh, err := os.Open(file)
		if err != nil {
			value.Fail("%v", err)
		}
		defer fh.Close()
		var out []value.Value
		sc := bufio.NewScanner(fh)
		for sc.Scan() {
			fields := strings.Split(sc.Text(), delim)
			names := make([]value.Str, 0, len(cols))
			vals := make([]value.Value, 0, len(cols))
			for i, col := range cols {
				if i < len(fields) {
					names = append(names, col.(value.Str))
					vals = append(vals, value.Intern(fields[i]))
				}
			}
			out = append(out, value.MakeRecord(names, vals))
		}
		return &value.Tuple{Elems: out}
	}})
	override("Statistics", "ChiSquare", builtin{arity: 3, fn: func(c *Ctx, env *Env, args []Node) value.Value {
		_, exp := value.FcnParts(argFcn(eval(args[0], env, c), 0, "ChiSquare"))
		_, act := value.FcnParts(argFcn(eval(args[1], env, c), 1, "ChiSquare"))
		alpha, err := strconv.ParseFloat(strArg(eval(args[2], env, c), 2, "ChiSquare"), 64)
		if err != nil {
			value.Fail("The third argument of ChiSquare should be a number as a string.")
		}
		var chi float64
		for i := range exp {
			e, a := float64(argInt(exp[i], 0, "ChiSquare")), float64(argInt(act[i], 1, "ChiSquare"))
			chi += (a - e) * (a - e) / e
		}
		return value.Bool(chi2Survival(chi, len(exp)-1) >= alpha)
	}})
	override("UndirectedGraphs", "SimplePath", fn1(func(_ *Ctx, g value.Value) value.Value {
		nodes, edges := graphParts(g)
		var out []value.Value
		var rec func(path []value.Value)
		rec = func(path []value.Value) {
			out = append(out, &value.Tuple{Elems: append([]value.Value(nil), path...)})
			last := path[len(path)-1]
			for _, n := range nodes {
				if inPath(path, n) || !value.Member(value.NewSet([]value.Value{last, n}), edges) {
					continue
				}
				rec(append(path, n))
			}
		}
		for _, n := range nodes {
			rec([]value.Value{n})
		}
		return value.NewSet(out)
	}))
}

func graphParts(g value.Value) ([]value.Value, value.Value) {
	n, ok1 := value.Apply(g, value.Intern("node"))
	e, ok2 := value.Apply(g, value.Intern("edge"))
	if !ok1 || !ok2 {
		value.Fail("The argument should be a graph [node |-> ..., edge |-> ...], but instead it is:\n%s", value.String(g))
	}
	return value.Enumerate(n).Elems, e
}

func inPath(path []value.Value, n value.Value) bool {
	for _, p := range path {
		if value.Equal(p, n) {
			return true
		}
	}
	return false
}

// reachable lists the nodes connected to m (undirected edges given as sets {a, b}).
func reachable(m value.Value, nodes []value.Value, edges value.Value) []value.Value {
	seen := []value.Value{m}
	for i := 0; i < len(seen); i++ {
		for _, n := range nodes {
			if !inPath(seen, n) && value.Member(value.NewSet([]value.Value{seen[i], n}), edges) {
				seen = append(seen, n)
			}
		}
	}
	return seen
}

func init() {
	override("UndirectedGraphs", "AreConnectedIn", builtin{arity: 3, fn: func(c *Ctx, env *Env, args []Node) value.Value {
		m, n := eval(args[0], env, c), eval(args[1], env, c)
		nodes, edges := graphParts(eval(args[2], env, c))
		if !inPath(nodes, m) || !inPath(nodes, n) {
			return value.Bool(false)
		}
		return value.Bool(inPath(reachable(m, nodes, edges), n))
	}})
	cc := func(g value.Value) value.Value {
		nodes, edges := graphParts(g)
		var comps []value.Value
		var done []value.Value
		for _, n := range nodes {
			if inPath(done, n) {
				continue
			}
			r := reachable(n, nodes, edges)
			done = append(done, r...)
			comps = append(comps, value.NewSet(append([]value.Value(nil), r...)))
		}
		return value.NewSet(comps)
	}
	override("UndirectedGraphs", "ConnectedComponents", fn1(func(_ *Ctx, g value.Value) value.Value { return cc(g) }))
	override("UndirectedGraphs", "IsStronglyConnected", fn1(func(_ *Ctx, g value.Value) value.Value {
		n, _ := value.Apply(g, value.Intern("node"))
		comps := value.Enumerate(cc(g)).Elems
		return value.Bool(len(comps) == 1 && value.Equal(comps[0], n) || len(comps) == 0 && value.Cardinality(n) == 0)
	}))
}
