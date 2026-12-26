package eval

import (
	"bufio"
	"math"
	"os"
	"regexp"
	"strconv"
	"strings"

	"github.com/taigrr/goat/tla/value"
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
		c.S.denyIO("CSVWrite")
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
		var se, sa float64
		for i := range exp {
			se += float64(argInt(exp[i], 0, "ChiSquare"))
			sa += float64(argInt(act[i], 1, "ChiSquare"))
		}
		var chi float64
		for i := range exp {
			// the expected counts are rescaled to the observed total
			e := float64(argInt(exp[i], 0, "ChiSquare")) * sa / se
			a := float64(argInt(act[i], 1, "ChiSquare"))
			chi += (a - e) * (a - e) / e
		}
		return value.Bool(chi2Survival(chi, len(exp)-1) >= alpha)
	}})

}

func inPath(path []value.Value, n value.Value) bool {
	for _, p := range path {
		if value.Equal(p, n) {
			return true
		}
	}
	return false
}
