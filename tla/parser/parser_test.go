package parser

import (
	"testing"

	"github.com/taigrr/everystate-go/tla/ast"
)

func TestExpr(t *testing.T) {
	cases := []struct{ in, want string }{
		{`a + b * c`, `(a + (b * c))`},
		{`a - b - c`, `((a - b) - c)`},
		{`~a = b`, `(~ (a = b))`},
		{`-a + b`, `((- a) + b)`},
		{`a \in S /\ b`, `((a \in S) /\ b)`},
		{`a => b /\ c`, `(a => (b /\ c))`},
		{`x' = x + 1`, `((x)' = (x + 1))`},
		{`f[x][y].z`, `(((f)[x])[y]).z`},
		{`SUBSET 1..3`, `(SUBSET (1 .. 3))`},
		{`DOMAIN f \cup g`, `((DOMAIN f) \cup g)`},
		{`A \X B \X C`, `(A \X B \X C)`},
		{`[][Next]_vars`, `([] [Next]_vars)`},
		{`WF_vars(Next)`, `WF_vars(Next)`},
		{`<<A>>_<<x, y>>`, `<<A>>_<<x, y>>`},
		{`{x \in S : x > 1}`, `{x \in S : (x > 1)}`},
		{`{x + 1 : x \in S}`, `{(x + 1) : x \in S}`},
		{`{<<a, b>> \in S \X T : a = b}`, `{<<a, b>> \in (S \X T) : (a = b)}`},
		{`[x \in S, y \in T |-> x]`, `[x \in S, y \in T |-> x]`},
		{`[a |-> 1, b |-> 2]`, `[a |-> 1, b |-> 2]`},
		{`[a : S, b : T]`, `[a : S, b : T]`},
		{`[S -> T]`, `[S -> T]`},
		{`[f EXCEPT ![1].a = @ + 1, !.b = 2]`, `[f EXCEPT ![1].a = (@ + 1), !.b = 2]`},
		{`IF a THEN b ELSE c + 1`, `(IF a THEN b ELSE (c + 1))`},
		{`CASE a -> 1 [] b -> 2 [] OTHER -> 3`, `(CASE a -> 1 [] b -> 2 [] OTHER -> 3)`},
		{`LET f(x) == x + 1 IN f(2)`, `(LET f(x) == (x + 1) IN f(2))`},
		{`\A x, y \in S, z \in T : x = z`, `(\A x, y \in S, z \in T : (x = z))`},
		{`\E x : P(x)`, `(\E x : P(x))`},
		{`CHOOSE x \in S : TRUE`, `(CHOOSE x \in S : TRUE)`},
		{`M!Op(1)!x`, `M!Op(1)!x`},
		{`"a\"b\n"`, `"a\"b\n"`},
		{`a \/ b \/ c`, `((a \/ b) \/ c)`},
		{`<<>>`, `<<>>`},
		{`{}`, `{}`},
		{`F(+, LAMBDA a, b : a)`, `F(+, (LAMBDA a, b : a))`},
		{`a <= b`, `(a <= b)`},
		{`a =< b`, `(a <= b)`},
		{`a \leq b`, `(a <= b)`},
		{`a /= b`, `(a # b)`},
		{`a \land b`, `(a /\ b)`},
		{`x ∈ S ∧ y ≠ 1`, `((x \in S) /\ (y # 1))`},
		{`\b101 + \hFF + \o17`, `((\b101 + \hFF) + \o17)`},
		{`1..N`, `(1 .. N)`},
		{`<(x, y)`, `(x < y)`},
		{`ENABLED A /\ B`, `((ENABLED A) /\ B)`},
		{`UNCHANGED <<x, y>>`, `(UNCHANGED <<x, y>>)`},
		{`<>[](x = 1)`, `(<> ([] (x = 1)))`},
		{`P ~> Q`, `(P ~> Q)`},
		{`lab :: x`, `(lab :: x)`},
		{`f @@ g @@ h`, `((f @@ g) @@ h)`},
		{`a :> 1 @@ b :> 2`, `((a :> 1) @@ (b :> 2))`},
	}
	for _, c := range cases {
		e, err := ParseExpr(c.in)
		if err != nil {
			t.Errorf("%s: %v", c.in, err)
			continue
		}
		if got := ast.String(e); got != c.want {
			t.Errorf("%s:\n got  %s\n want %s", c.in, got, c.want)
		}
	}
}

func TestJunctionLayout(t *testing.T) {
	src := "---- MODULE M ----\nInit == /\\ a\n        /\\ \\/ b\n           \\/ c\n        /\\ d\nNext == e\n===="
	m, err := ParseModule(src)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := ast.String(m.Units[0].(*ast.OpDef).Body), `((a /\ (b \/ c)) /\ d)`; got != want {
		t.Errorf("got %s want %s", got, want)
	}
	if len(m.Units) != 2 {
		t.Errorf("units: %d", len(m.Units))
	}
}

func TestPrecedenceConflicts(t *testing.T) {
	for _, in := range []string{`SUBSET S \cup T`, `2 * -x`, `[]x = 1`, `DOMAIN f .. 2`} {
		_, err := ParseExpr(in)
		if pe, ok := err.(*Error); !ok || pe.Kind != "precedence" {
			t.Errorf("%s: want precedence conflict, got %v", in, err)
		}
	}
	for _, in := range []string{`1 + -1`, `~a = b`, `{1} \cup SUBSET {1}`, `SUBSET S .. 3`} {
		if _, err := ParseExpr(in); err != nil {
			t.Errorf("%s: %v", in, err)
		}
	}
}

func FuzzParseModule(f *testing.F) {
	f.Add("---- MODULE M ----\nEXTENDS Naturals\nVARIABLE x\nInit == x = 0\nNext == x' = x + 1\n====")
	f.Add("---- MODULE M ----\nA == /\\ [f EXCEPT ![1] = {y \\in S : y}]\n     /\\ \\E <<a, b>> \\in S : CASE a -> 1 [] OTHER -> 2\n====")
	f.Fuzz(func(t *testing.T, s string) {
		m, err := ParseModule(s)
		if err != nil {
			return
		}
		for _, u := range m.Units {
			if d, ok := u.(*ast.OpDef); ok {
				_ = ast.String(d.Body)
			}
		}
	})
}
