// Package parser parses TLA+ modules into an ast.Module.
package parser

import (
	"fmt"
	"regexp"

	"github.com/taigrr/goat/tla/ast"
	"github.com/taigrr/goat/tla/lexer"
)

// Error is a syntax error.
type Error struct {
	Pos lexer.Pos
	Msg string
	// Kind is "syntax", "precedence" or "lexical".
	Kind string
	// For precedence conflicts: the operator, its span and the other operator.
	Op1     string
	Op1Span ast.Span
	Op2     string
}

func (e *Error) Error() string { return fmt.Sprintf("%s: %s", e.Pos, e.Msg) }

type opInfo struct {
	lo, hi int
	assoc  bool
}

var infixOps = map[string]opInfo{
	`=>`:   {1, 1, false},
	`-+->`: {2, 2, false}, `~>`: {2, 2, false}, `<=>`: {2, 2, false},
	`/\`: {3, 3, true}, `\/`: {3, 3, true},
	`#`: {5, 5, false}, `-|`: {5, 5, false}, `::=`: {5, 5, false}, `:=`: {5, 5, false}, `<`: {5, 5, false},
	`=`: {5, 5, false}, `=|`: {5, 5, false}, `>`: {5, 5, false}, `\approx`: {5, 5, false},
	`\asymp`: {5, 5, false}, `\cong`: {5, 5, false}, `\doteq`: {5, 5, false}, `>=`: {5, 5, false},
	`\gg`: {5, 5, false}, `\in`: {5, 5, false}, `<=`: {5, 5, false}, `\ll`: {5, 5, false},
	`\notin`: {5, 5, false}, `\prec`: {5, 5, false}, `\preceq`: {5, 5, false}, `\propto`: {5, 5, false},
	`\sim`: {5, 5, false}, `\simeq`: {5, 5, false}, `\sqsubset`: {5, 5, false}, `\sqsubseteq`: {5, 5, false},
	`\sqsupset`: {5, 5, false}, `\sqsupseteq`: {5, 5, false}, `\subset`: {5, 5, false},
	`\subseteq`: {5, 5, false}, `\succ`: {5, 5, false}, `\succeq`: {5, 5, false}, `\supset`: {5, 5, false},
	`\supseteq`: {5, 5, false}, `|-`: {5, 5, false}, `|=`: {5, 5, false},
	`\cdot`: {5, 14, true},
	`@@`:    {6, 6, true},
	`:>`:    {7, 7, false}, `<:`: {7, 7, false},
	`\`: {8, 8, false}, `\cap`: {8, 8, true}, `\cup`: {8, 8, true},
	`...`: {9, 9, false}, `..`: {9, 9, false},
	`!!`: {9, 13, false}, `##`: {9, 13, true}, `$`: {9, 13, true}, `$$`: {9, 13, true}, `??`: {9, 13, true},
	`\sqcap`: {9, 13, true}, `\sqcup`: {9, 13, true}, `\uplus`: {9, 13, true},
	`\wr`: {9, 14, false},
	`(+)`: {10, 10, true}, `+`: {10, 10, true}, `++`: {10, 10, true},
	`%`: {10, 11, false}, `%%`: {10, 11, true}, `|`: {10, 11, true}, `||`: {10, 11, true},
	`\X`:  {10, 13, false},
	`(-)`: {11, 11, true}, `-`: {11, 11, true}, `--`: {11, 11, true},
	`&`: {13, 13, true}, `&&`: {13, 13, true}, `(.)`: {13, 13, true}, `(/)`: {13, 13, false},
	`(\X)`: {13, 13, true}, `*`: {13, 13, true}, `**`: {13, 13, true}, `/`: {13, 13, false},
	`//`: {13, 13, false}, `\bigcirc`: {13, 13, true}, `\bullet`: {13, 13, true}, `\div`: {13, 13, false},
	`\o`: {13, 13, true}, `\star`: {13, 13, true},
	`^`: {14, 14, false}, `^^`: {14, 14, false},
}

var prefixOps = map[string]opInfo{
	`~`: {4, 4, false}, `ENABLED`: {4, 15, false}, `UNCHANGED`: {4, 15, false}, `[]`: {4, 15, false},
	`<>`: {4, 15, false}, `SUBSET`: {8, 8, false}, `UNION`: {8, 8, false}, `DOMAIN`: {9, 9, false},
	`-`: {12, 12, false},
}

var postfixOps = map[string]bool{`'`: true, `^+`: true, `^*`: true, `^#`: true}

// IsInfix reports whether op is a TLA+ infix operator.
func IsInfix(op string) bool { _, ok := infixOps[op]; return ok }

type parser struct {
	toks  []lexer.Token
	i     int
	fence int // tokens at a column <= fence are hidden (bulleted lists)
	mod   string
}

var headerRe = regexp.MustCompile(`-{4,}[ \t]*MODULE`)

// ParseModule parses the first module in src (text before its header is ignored).
func ParseModule(src string) (*ast.Module, error) {
	loc := headerRe.FindStringIndex(src)
	if loc == nil {
		return nil, &Error{Pos: lexer.Pos{Line: 1, Col: 1}, Msg: "no module header found", Kind: "syntax"}
	}
	// Blank out the text before the header but keep line/column numbering.
	pre := []byte(src[:loc[0]])
	for i, c := range pre {
		if c != '\n' {
			pre[i] = ' '
		}
	}
	toks, err := lexer.Tokenize(string(pre) + src[loc[0]:])
	if err != nil {
		le := err.(*lexer.Error)
		// a lexical error after the end of the module is not an error
		if end := moduleEnd(toks); end >= 0 {
			toks = append(toks[:end+1], lexer.Token{Kind: lexer.EOF, Pos: le.Pos})
		} else {
			return nil, &Error{Pos: le.Pos, Msg: le.Msg, Kind: "lexical"}
		}
	}
	p := &parser{toks: toks, fence: 0}
	m, err := p.module()
	if err != nil {
		return nil, err
	}
	return m, nil
}

// moduleEnd returns the index of the ==== that closes the outermost module, or -1.
func moduleEnd(toks []lexer.Token) int {
	depth := 0
	for i, t := range toks {
		switch t.Kind {
		case lexer.ModuleBegin:
			depth++
		case lexer.ModuleEnd:
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}

// ParseExpr parses a standalone expression (used by tests and the cfg parser).
func ParseExpr(src string) (ast.Expr, error) {
	toks, err := lexer.Tokenize(src)
	if err != nil {
		le := err.(*lexer.Error)
		return nil, &Error{Pos: le.Pos, Msg: le.Msg, Kind: "lexical"}
	}
	p := &parser{toks: toks}
	e, err := p.expr()
	if err != nil {
		return nil, err
	}
	if t := p.peek(); t.Kind != lexer.EOF {
		return nil, p.errAt(t, "unexpected %s", t)
	}
	return e, nil
}

// --- token helpers ---

func (p *parser) raw() lexer.Token { return p.toks[p.i] }

func (p *parser) rawAt(k int) lexer.Token {
	if p.i+k >= len(p.toks) {
		return p.toks[len(p.toks)-1]
	}
	return p.toks[p.i+k]
}

var eofTok = lexer.Token{Kind: lexer.EOF}

func (p *parser) hidden(t lexer.Token) bool { return t.Kind != lexer.EOF && t.Pos.Col <= p.fence }

func (p *parser) peek() lexer.Token {
	t := p.toks[p.i]
	if p.hidden(t) {
		e := eofTok
		e.Pos = t.Pos
		return e
	}
	return t
}

func (p *parser) peekAt(k int) lexer.Token {
	t := p.rawAt(k)
	for j := 0; j <= k; j++ {
		if p.hidden(p.rawAt(j)) {
			return eofTok
		}
	}
	return t
}

func (p *parser) next() lexer.Token {
	t := p.peek()
	if t.Kind != lexer.EOF {
		p.i++
	}
	return t
}

func (p *parser) prevEnd() lexer.Pos {
	if p.i == 0 {
		return lexer.Pos{}
	}
	return p.toks[p.i-1].End
}

func (p *parser) is(text string) bool {
	t := p.peek()
	return (t.Kind == lexer.Op || t.Kind == lexer.Keyword) && t.Text == text
}

func (p *parser) isAt(k int, text string) bool {
	t := p.peekAt(k)
	return (t.Kind == lexer.Op || t.Kind == lexer.Keyword) && t.Text == text
}

func (p *parser) accept(text string) bool {
	if p.is(text) {
		p.i++
		return true
	}
	return false
}

func (p *parser) errAt(t lexer.Token, f string, a ...any) error {
	return &Error{Pos: t.Pos, Msg: fmt.Sprintf(f, a...), Kind: "syntax"}
}

func (p *parser) expect(text string) (lexer.Token, error) {
	t := p.peek()
	if (t.Kind == lexer.Op || t.Kind == lexer.Keyword) && t.Text == text {
		p.i++
		return t, nil
	}
	return t, p.errAt(t, "expected %s but found %s", text, t)
}

func (p *parser) ident() (lexer.Token, error) {
	t := p.peek()
	if t.Kind != lexer.Ident {
		return t, p.errAt(t, "expected identifier but found %s", t)
	}
	p.i++
	return t, nil
}

func span(a, b lexer.Pos) ast.Span { return ast.Span{Start: a, End: b} }

// --- modules ---

func (p *parser) module() (*ast.Module, error) {
	begin := p.next()
	if begin.Kind != lexer.ModuleBegin {
		return nil, p.errAt(begin, "expected module header but found %s", begin)
	}
	name, err := p.ident()
	if err != nil {
		return nil, err
	}
	m := &ast.Module{Name: name.Text}
	p.mod = name.Text
	if t := p.peek(); t.Kind == lexer.Separator {
		p.i++
	} else {
		return nil, p.errAt(t, "expected ---- after module name but found %s", t)
	}
	if p.accept("EXTENDS") {
		for {
			id, err := p.ident()
			if err != nil {
				return nil, err
			}
			m.Extends = append(m.Extends, id.Text)
			if !p.accept(",") {
				break
			}
		}
	}
	for {
		t := p.peek()
		switch t.Kind {
		case lexer.ModuleEnd:
			p.i++
			m.Span = span(begin.Pos, t.End)
			return m, nil
		case lexer.EOF:
			return nil, p.errAt(t, "missing ==== at the end of module %s", m.Name)
		case lexer.Separator:
			p.i++
			continue
		case lexer.ModuleBegin:
			saved := p.mod
			sub, err := p.module()
			p.mod = saved
			if err != nil {
				return nil, err
			}
			m.Units = append(m.Units, &ast.SubModule{Module: sub})
			continue
		}
		u, err := p.unit()
		if err != nil {
			return nil, err
		}
		if u != nil {
			m.Units = append(m.Units, u)
		}
	}
}

func (p *parser) unit() (ast.Unit, error) {
	t := p.peek()
	local := false
	if t.Kind == lexer.Keyword && t.Text == "LOCAL" {
		p.i++
		local = true
		t = p.peek()
	}
	if t.Kind == lexer.Keyword {
		switch t.Text {
		case "CONSTANT", "CONSTANTS":
			p.i++
			c := &ast.Constants{}
			for {
				d, err := p.opDecl()
				if err != nil {
					return nil, err
				}
				c.Decls = append(c.Decls, d)
				if !p.accept(",") {
					break
				}
			}
			c.Span = span(t.Pos, p.prevEnd())
			return c, nil
		case "VARIABLE", "VARIABLES":
			p.i++
			v := &ast.Variables{}
			for {
				id, err := p.ident()
				if err != nil {
					return nil, err
				}
				v.Names = append(v.Names, ast.OpDecl{Span: span(id.Pos, id.End), Name: id.Text})
				if !p.accept(",") {
					break
				}
			}
			v.Span = span(t.Pos, p.prevEnd())
			return v, nil
		case "ASSUME", "ASSUMPTION", "AXIOM":
			p.i++
			a := &ast.Assume{Kind: t.Text}
			if p.peek().Kind == lexer.Ident && p.isAt(1, "==") {
				a.Name = p.next().Text
				p.i++
			}
			e, err := p.expr()
			if err != nil {
				return nil, err
			}
			a.Expr = e
			a.Span = span(t.Pos, p.prevEnd())
			return a, nil
		case "THEOREM", "LEMMA", "PROPOSITION", "COROLLARY":
			p.i++
			th := &ast.Theorem{}
			if p.peek().Kind == lexer.Ident && p.isAt(1, "==") {
				th.Name = p.next().Text
				p.i++
			}
			e, err := p.theoremBody()
			if err != nil {
				return nil, err
			}
			th.Expr = e
			th.Span = span(t.Pos, p.prevEnd())
			p.skipProof()
			return th, nil
		case "RECURSIVE":
			p.i++
			r := &ast.Recursive{}
			for {
				d, err := p.opDecl()
				if err != nil {
					return nil, err
				}
				r.Decls = append(r.Decls, d)
				if !p.accept(",") {
					break
				}
			}
			r.Span = span(t.Pos, p.prevEnd())
			return r, nil
		case "INSTANCE":
			inst, err := p.instance()
			if err != nil {
				return nil, err
			}
			inst.Local = local
			return inst, nil
		case "USE", "HIDE":
			p.skipProof()
			return nil, nil
		}
	}
	return p.definition(local)
}

func (p *parser) theoremBody() (ast.Expr, error) {
	// ASSUME ... PROVE forms are not model-checked; skip them.
	if p.is("ASSUME") {
		start := p.peek()
		for p.peek().Kind != lexer.EOF && !(p.peek().Kind == lexer.Ident && p.peek().Text == "PROVE") {
			p.i++
		}
		p.i++
		e, err := p.expr()
		if err != nil {
			return nil, err
		}
		_ = start
		return e, nil
	}
	return p.expr()
}

var proofWords = map[string]bool{"PROOF": true, "BY": true, "OBVIOUS": true, "OMITTED": true, "QED": true,
	"DEF": true, "DEFS": true, "HAVE": true, "TAKE": true, "WITNESS": true, "PICK": true, "SUFFICES": true,
	"USE": true, "HIDE": true, "DEFINE": true, "ONLY": true, "NEW": true, "ASSUME": true}

// skipProof skips a proof following a theorem: tokens up to the next unit at the left margin.
func (p *parser) skipProof() {
	t := p.peek()
	if !(t.Kind == lexer.Keyword && proofWords[t.Text]) && !p.isStepStart() {
		return
	}
	for {
		t := p.peek()
		if t.Kind == lexer.EOF || t.Kind == lexer.ModuleEnd || t.Kind == lexer.Separator || t.Kind == lexer.ModuleBegin {
			return
		}
		if t.Pos.Col == 1 && !p.isStepStart() && !(t.Kind == lexer.Keyword && proofWords[t.Text]) && p.prevEnd().Line < t.Pos.Line {
			return
		}
		p.i++
	}
}

func (p *parser) isStepStart() bool {
	return p.is("<") && (p.peekAt(1).Kind == lexer.Number || p.isAt(1, "*") || p.isAt(1, "+")) && p.isAt(2, ">")
}

func (p *parser) opDecl() (ast.OpDecl, error) {
	t := p.peek()
	// _ op _ , op _ , _ op
	if t.Kind == lexer.Op && t.Text == "_" {
		p.i++
		op := p.next()
		if p.accept("_") {
			return ast.OpDecl{Span: span(t.Pos, p.prevEnd()), Name: op.Text, Arity: 2}, nil
		}
		return ast.OpDecl{Span: span(t.Pos, op.End), Name: op.Text, Arity: 1}, nil
	}
	if t.Kind == lexer.Op && t.Text != "_" && p.isAt(1, "_") {
		p.i += 2
		name := t.Text
		if name == "-" {
			name = "-."
		}
		return ast.OpDecl{Span: span(t.Pos, p.prevEnd()), Name: name, Arity: 1}, nil
	}
	if t.Kind == lexer.Op && t.Text == "-" && p.isAt(1, ".") && p.isAt(2, "_") {
		p.i += 3
		return ast.OpDecl{Span: span(t.Pos, p.prevEnd()), Name: "-.", Arity: 1}, nil
	}
	id, err := p.ident()
	if err != nil {
		return ast.OpDecl{}, err
	}
	d := ast.OpDecl{Name: id.Text}
	if p.accept("(") {
		for {
			if _, err := p.expect("_"); err != nil {
				return d, err
			}
			d.Arity++
			if !p.accept(",") {
				break
			}
		}
		if _, err := p.expect(")"); err != nil {
			return d, err
		}
	}
	d.Span = span(id.Pos, p.prevEnd())
	return d, nil
}

func (p *parser) instance() (*ast.Instance, error) {
	kw, err := p.expect("INSTANCE")
	if err != nil {
		return nil, err
	}
	id, err := p.ident()
	if err != nil {
		return nil, err
	}
	inst := &ast.Instance{Module: id.Text}
	if p.accept("WITH") {
		for {
			st := p.peek()
			var name string
			switch {
			case st.Kind == lexer.Ident:
				name = st.Text
				p.i++
			case st.Kind == lexer.Op && st.Text == "-" && p.isAt(1, "."):
				name = "-."
				p.i += 2
			case st.Kind == lexer.Op || st.Kind == lexer.Keyword:
				name = st.Text
				p.i++
			default:
				return nil, p.errAt(st, "expected substitution but found %s", st)
			}
			if _, err := p.expect("<-"); err != nil {
				return nil, err
			}
			e, err := p.argExpr()
			if err != nil {
				return nil, err
			}
			inst.Subs = append(inst.Subs, ast.Subst{Span: span(st.Pos, p.prevEnd()), Name: name, Expr: e})
			if !p.accept(",") {
				break
			}
		}
	}
	inst.Span = span(kw.Pos, p.prevEnd())
	return inst, nil
}

// definition parses one of
//
//	Name == e | Name(params) == e | Name[bounds] == e | Name == INSTANCE ...
//	a OP b == e | OP a == e | a OP == e
func (p *parser) definition(local bool) (ast.Unit, error) {
	t := p.peek()
	start := t.Pos
	switch {
	case t.Kind == lexer.Ident && p.isAt(1, "["):
		// function definition
		p.i += 2
		bounds, err := p.bounds(true)
		if err != nil {
			return nil, err
		}
		if _, err := p.expect("]"); err != nil {
			return nil, err
		}
		if _, err := p.expect("=="); err != nil {
			return nil, err
		}
		body, err := p.expr()
		if err != nil {
			return nil, err
		}
		return &ast.FuncDef{Span: span(start, p.prevEnd()), Name: t.Text, Bounds: bounds, Body: body, Local: local}, nil
	case t.Kind == lexer.Ident && (p.isAt(1, "==") || p.isAt(1, "(")):
		p.i++
		var params []ast.OpDecl
		if p.accept("(") {
			for {
				d, err := p.opDecl()
				if err != nil {
					return nil, err
				}
				params = append(params, d)
				if !p.accept(",") {
					break
				}
			}
			if _, err := p.expect(")"); err != nil {
				return nil, err
			}
		}
		if _, err := p.expect("=="); err != nil {
			return nil, err
		}
		if p.is("INSTANCE") {
			inst, err := p.instance()
			if err != nil {
				return nil, err
			}
			inst.Name, inst.Params, inst.Local = t.Text, params, local
			inst.Span = span(start, p.prevEnd())
			return inst, nil
		}
		body, err := p.expr()
		if err != nil {
			return nil, err
		}
		return &ast.OpDef{Span: span(start, p.prevEnd()), Name: t.Text, Params: params, Body: body, Local: local}, nil
	case t.Kind == lexer.Ident && p.peekAt(1).Kind == lexer.Op && IsInfix(p.peekAt(1).Text) && p.peekAt(2).Kind == lexer.Ident && p.isAt(3, "=="):
		op := p.peekAt(1)
		b := p.peekAt(2)
		p.i += 4
		body, err := p.expr()
		if err != nil {
			return nil, err
		}
		return &ast.OpDef{Span: span(start, p.prevEnd()), Name: op.Text, Fix: "infix", Local: local,
			Params: []ast.OpDecl{{Span: span(t.Pos, t.End), Name: t.Text}, {Span: span(b.Pos, b.End), Name: b.Text}}, Body: body}, nil
	case t.Kind == lexer.Ident && p.peekAt(1).Kind == lexer.Op && postfixOps[p.peekAt(1).Text] && p.isAt(2, "=="):
		op := p.peekAt(1)
		p.i += 3
		body, err := p.expr()
		if err != nil {
			return nil, err
		}
		return &ast.OpDef{Span: span(start, p.prevEnd()), Name: op.Text, Fix: "postfix", Local: local,
			Params: []ast.OpDecl{{Span: span(t.Pos, t.End), Name: t.Text}}, Body: body}, nil
	case (t.Kind == lexer.Op || t.Kind == lexer.Keyword) && (prefixOps[t.Text] != opInfo{} || t.Text == "-"):
		name := t.Text
		k := 1
		if name == "-" {
			name = "-."
			if p.isAt(1, ".") {
				k = 2
			}
		}
		a := p.peekAt(k)
		if a.Kind == lexer.Ident && p.isAt(k+1, "==") {
			p.i += k + 2
			body, err := p.expr()
			if err != nil {
				return nil, err
			}
			return &ast.OpDef{Span: span(start, p.prevEnd()), Name: name, Fix: "prefix", Local: local,
				Params: []ast.OpDecl{{Span: span(a.Pos, a.End), Name: a.Text}}, Body: body}, nil
		}
	}
	return nil, p.errAt(t, "expected a definition but found %s", t)
}

// --- expressions ---

func (p *parser) expr() (ast.Expr, error) { return p.binary(0) }

// binary parses an expression whose infix operators all have a precedence of at least min.
func (p *parser) binary(min int) (ast.Expr, error) {
	left, err := p.unary()
	if err != nil {
		return nil, err
	}
	return p.binaryRest(left, min)
}

func (p *parser) binaryRest(left ast.Expr, min int) (ast.Expr, error) {
	for {
		t := p.peek()
		if t.Kind != lexer.Op {
			return left, nil
		}
		info, ok := infixOps[t.Text]
		if !ok || info.lo < min || t.Text == "<" && p.isStepStart() {
			return left, nil
		}
		p.i++
		if t.Text == `\X` {
			args := []ast.Expr{left}
			for {
				r, err := p.binaryRight(info, t)
				if err != nil {
					return nil, err
				}
				args = append(args, r)
				if !p.accept(`\X`) {
					break
				}
			}
			left = &ast.Apply{Span: span(startOf(left), p.prevEnd()), Op: `\X`, Args: args, OpSpan: span(t.Pos, t.End)}
			continue
		}
		right, err := p.binaryRight(info, t)
		if err != nil {
			return nil, err
		}
		left = &ast.Apply{Span: span(startOf(left), right.GetSpan().End), Op: t.Text, Args: []ast.Expr{left, right}, OpSpan: span(t.Pos, t.End)}
	}
}

func (p *parser) binaryRight(info opInfo, op lexer.Token) (ast.Expr, error) {
	// SANY rejects prefix minus as the right operand of an infix operator that binds tighter.
	if p.is("-") && info.lo > prefixOps["-"].hi {
		return nil, &Error{Pos: op.Pos, Kind: "precedence", Op1: op.Text, Op1Span: span(op.Pos, op.End), Op2: "-.",
			Msg: fmt.Sprintf("Precedence conflict between ops %s and -.", op.Text)}
	}
	return p.binary(info.hi + 1)
}

func (p *parser) unary() (ast.Expr, error) {
	t := p.peek()
	if t.Kind == lexer.Op || t.Kind == lexer.Keyword {
		if info, ok := prefixOps[t.Text]; ok {
			p.i++
			operand, err := p.binary(info.hi + 1)
			if err != nil {
				return nil, err
			}
			name := t.Text
			if name == "-" {
				name = "-."
			}
			// SANY: an infix operator whose precedence overlaps the prefix operator's is a conflict.
			if n := p.peek(); n.Kind == lexer.Op {
				if ii, ok := infixOps[n.Text]; ok && ii.lo <= info.hi && ii.hi >= info.lo {
					return nil, &Error{Pos: t.Pos, Kind: "precedence", Op1: name, Op1Span: span(t.Pos, t.End), Op2: n.Text,
						Msg: fmt.Sprintf("Precedence conflict between ops %s and %s", name, n.Text)}
				}
			}
			return &ast.Apply{Span: span(t.Pos, operand.GetSpan().End), Op: name, Args: []ast.Expr{operand}, OpSpan: span(t.Pos, t.End)}, nil
		}
	}
	return p.postfix()
}

func (p *parser) postfix() (ast.Expr, error) {
	e, err := p.primary()
	if err != nil {
		return nil, err
	}
	for {
		t := p.peek()
		if t.Kind != lexer.Op {
			return e, nil
		}
		switch {
		case postfixOps[t.Text]:
			p.i++
			e = &ast.Apply{Span: span(startOf(e), t.End), Op: t.Text, Args: []ast.Expr{e}, OpSpan: span(t.Pos, t.End)}
		case t.Text == "[":
			p.i++
			args, err := p.exprList("]")
			if err != nil {
				return nil, err
			}
			e = &ast.FuncApp{Span: span(startOf(e), p.prevEnd()), Fn: e, Args: args}
		case t.Text == "." && p.peekAt(1).Kind == lexer.Ident:
			p.i++
			f := p.next()
			e = &ast.Dot{Span: span(startOf(e), f.End), Rec: e, Field: f.Text}
		default:
			return e, nil
		}
	}
}

// exprList parses "e, e, ..." up to and including the closing token.
func (p *parser) exprList(close string) ([]ast.Expr, error) {
	var out []ast.Expr
	saved := p.fence
	p.fence = 0
	defer func() { p.fence = saved }()
	for {
		e, err := p.expr()
		if err != nil {
			return nil, err
		}
		out = append(out, e)
		if p.accept(",") {
			continue
		}
		if _, err := p.expect(close); err != nil {
			return nil, err
		}
		return out, nil
	}
}

// argExpr parses an operator argument: an expression, LAMBDA, or a bare operator symbol.
func (p *parser) argExpr() (ast.Expr, error) {
	t := p.peek()
	if t.Kind == lexer.Op && (IsInfix(t.Text) || t.Text == "-") && (p.isAt(1, ",") || p.isAt(1, ")")) {
		p.i++
		return &ast.OpRef{Span: span(t.Pos, t.End), Op: t.Text}, nil
	}
	return p.expr()
}

func (p *parser) primary() (ast.Expr, error) {
	t := p.peek()
	switch t.Kind {
	case lexer.EOF:
		return nil, p.errAt(t, "unexpected end of expression")
	case lexer.Number:
		p.i++
		return &ast.Num{Span: span(t.Pos, t.End), Text: t.Text}, nil
	case lexer.String:
		p.i++
		return &ast.Str{Span: span(t.Pos, t.End), Value: t.Str}, nil
	case lexer.Ident:
		return p.identExpr()
	case lexer.Keyword:
		switch t.Text {
		case "TRUE", "FALSE":
			p.i++
			return &ast.Bool{Span: span(t.Pos, t.End), Value: t.Text == "TRUE"}, nil
		case "BOOLEAN", "STRING":
			p.i++
			return &ast.Builtin{Span: span(t.Pos, t.End), Name: t.Text}, nil
		case "IF":
			return p.ifExpr()
		case "CASE":
			return p.caseExpr()
		case "LET":
			return p.letExpr()
		case "CHOOSE":
			p.i++
			b, err := p.bound()
			if err != nil {
				return nil, err
			}
			if _, err := p.expect(":"); err != nil {
				return nil, err
			}
			body, err := p.expr()
			if err != nil {
				return nil, err
			}
			return &ast.Choose{Span: span(t.Pos, body.GetSpan().End), Bound: b, Body: body}, nil
		case "LAMBDA":
			p.i++
			var params []string
			for {
				id, err := p.ident()
				if err != nil {
					return nil, err
				}
				params = append(params, id.Text)
				if !p.accept(",") {
					break
				}
			}
			if _, err := p.expect(":"); err != nil {
				return nil, err
			}
			body, err := p.expr()
			if err != nil {
				return nil, err
			}
			return &ast.Lambda{Span: span(t.Pos, body.GetSpan().End), Params: params, Body: body}, nil
		case "WF_", "SF_":
			p.i++
			sub, err := p.subscript()
			if err != nil {
				return nil, err
			}
			if _, err := p.expect("("); err != nil {
				return nil, err
			}
			saved := p.fence
			p.fence = 0
			a, err := p.expr()
			p.fence = saved
			if err != nil {
				return nil, err
			}
			end, err := p.expect(")")
			if err != nil {
				return nil, err
			}
			return &ast.Fair{Span: span(t.Pos, end.End), Strong: t.Text == "SF_", Sub: sub, Action: a}, nil
		}
	case lexer.Op:
		if IsInfix(t.Text) && p.isAt(1, "(") && p.peekAt(1).Pos.Offset == t.End.Offset+len(t.Text[len(t.Text)-1:]) {
			// an infix operator applied with call syntax: <(x, y)
			p.i += 2
			args, err := p.exprList(")")
			if err != nil {
				return nil, err
			}
			return &ast.Apply{Span: span(t.Pos, p.prevEnd()), Op: t.Text, Args: args, OpSpan: span(t.Pos, t.End)}, nil
		}
		switch t.Text {
		case "(":
			p.i++
			saved := p.fence
			p.fence = 0
			e, err := p.expr()
			p.fence = saved
			if err != nil {
				return nil, err
			}
			end, err := p.expect(")")
			if err != nil {
				return nil, err
			}
			return &ast.Paren{Span: span(t.Pos, end.End), X: e}, nil
		case "<<":
			p.i++
			var elems []ast.Expr
			if !p.is(">>") {
				var err error
				elems, err = p.exprList(">>")
				if err != nil {
					return nil, err
				}
			} else {
				p.i++
			}
			end := p.prevEnd()
			if p.is("_") {
				p.i++
				sub, err := p.subscript()
				if err != nil {
					return nil, err
				}
				if len(elems) != 1 {
					return nil, p.errAt(t, "<<A>>_v needs one action")
				}
				return &ast.ActionSub{Span: span(t.Pos, p.prevEnd()), Action: elems[0], Sub: sub}, nil
			}
			return &ast.Tuple{Span: span(t.Pos, end), Elems: elems}, nil
		case "{":
			return p.setExpr()
		case "[":
			return p.bracketExpr()
		case `/\`, `\/`:
			return p.junction()
		case `\A`, `\E`, `\AA`, `\EE`:
			p.i++
			var bounds []ast.Bound
			var err error
			if t.Text == `\AA` || t.Text == `\EE` {
				bounds, err = p.bounds(false)
			} else {
				bounds, err = p.bounds(false)
			}
			if err != nil {
				return nil, err
			}
			if _, err := p.expect(":"); err != nil {
				return nil, err
			}
			body, err := p.expr()
			if err != nil {
				return nil, err
			}
			return &ast.Quant{Span: span(t.Pos, body.GetSpan().End), Op: t.Text, Bounds: bounds, Body: body}, nil
		case "@":
			p.i++
			return &ast.At{Span: span(t.Pos, t.End)}, nil
		}
	}
	return nil, p.errAt(t, "unexpected %s", t)
}

// subscript parses the v of [A]_v, <<A>>_v, WF_v(A): an identifier, a tuple, or a parenthesized expression.
func (p *parser) subscript() (ast.Expr, error) {
	t := p.peek()
	switch {
	case t.Kind == lexer.Ident:
		p.i++
		var e ast.Expr = &ast.Name{Span: span(t.Pos, t.End), Name: t.Text}
		if p.is("!") {
			return p.qualified(e.(*ast.Name), nil, t)
		}
		return e, nil
	case t.Kind == lexer.Op && (t.Text == "<<" || t.Text == "("):
		return p.primary()
	}
	return nil, p.errAt(t, "expected a subscript but found %s", t)
}

func (p *parser) identExpr() (ast.Expr, error) {
	t := p.next()
	var args []ast.Expr
	hasArgs := false
	if p.is("(") {
		p.i++
		hasArgs = true
		saved := p.fence
		p.fence = 0
		for {
			a, err := p.argExpr()
			if err != nil {
				p.fence = saved
				return nil, err
			}
			args = append(args, a)
			if !p.accept(",") {
				break
			}
		}
		p.fence = saved
		if _, err := p.expect(")"); err != nil {
			return nil, err
		}
	}
	// label
	if p.is("::") {
		var params []string
		for _, a := range args {
			n, ok := a.(*ast.Name)
			if !ok {
				return nil, p.errAt(t, "bad label parameters")
			}
			params = append(params, n.Name)
		}
		p.i++
		body, err := p.expr()
		if err != nil {
			return nil, err
		}
		return &ast.Label{Span: span(t.Pos, body.GetSpan().End), Name: t.Text, Params: params, Body: body}, nil
	}
	if p.is("!") {
		return p.qualified(&ast.Name{Span: span(t.Pos, t.End), Name: t.Text}, args, t)
	}
	if hasArgs {
		return &ast.Apply{Span: span(t.Pos, p.prevEnd()), Op: t.Text, Args: args, OpSpan: span(t.Pos, t.End)}, nil
	}
	return &ast.Name{Span: span(t.Pos, t.End), Name: t.Text}, nil
}

func (p *parser) qualified(first *ast.Name, args []ast.Expr, start lexer.Token) (ast.Expr, error) {
	q := &ast.Qualified{Path: []ast.PathElem{{Name: first.Name, Args: args, Span: span(start.Pos, p.prevEnd())}}}
	for p.accept("!") {
		t := p.peek()
		var el ast.PathElem
		switch {
		case t.Kind == lexer.Ident || t.Kind == lexer.Number:
			p.i++
			el.Name = t.Text
		case t.Kind == lexer.Op && (t.Text == "<<" || t.Text == ">>" || t.Text == ":" || t.Text == "@" || IsInfix(t.Text) || postfixOps[t.Text]):
			p.i++
			el.Name = t.Text
		case t.Kind == lexer.Keyword:
			p.i++
			el.Name = t.Text
		case t.Kind == lexer.Op && t.Text == "(":
			el.Name = ""
		default:
			return nil, p.errAt(t, "unexpected %s after !", t)
		}
		if p.is("(") {
			p.i++
			saved := p.fence
			p.fence = 0
			for {
				a, err := p.argExpr()
				if err != nil {
					p.fence = saved
					return nil, err
				}
				el.Args = append(el.Args, a)
				if !p.accept(",") {
					break
				}
			}
			p.fence = saved
			if _, err := p.expect(")"); err != nil {
				return nil, err
			}
		}
		el.Span = span(t.Pos, p.prevEnd())
		q.Path = append(q.Path, el)
	}
	q.Span = span(start.Pos, p.prevEnd())
	return q, nil
}

func (p *parser) ifExpr() (ast.Expr, error) {
	t := p.next()
	c, err := p.expr()
	if err != nil {
		return nil, err
	}
	if _, err := p.expect("THEN"); err != nil {
		return nil, err
	}
	a, err := p.expr()
	if err != nil {
		return nil, err
	}
	if _, err := p.expect("ELSE"); err != nil {
		return nil, err
	}
	b, err := p.expr()
	if err != nil {
		return nil, err
	}
	return &ast.If{Span: span(t.Pos, b.GetSpan().End), Cond: c, Then: a, Else: b}, nil
}

func (p *parser) caseExpr() (ast.Expr, error) {
	t := p.next()
	c := &ast.Case{}
	for {
		st := p.peek()
		if p.accept("OTHER") {
			if _, err := p.expect("->"); err != nil {
				return nil, err
			}
			e, err := p.expr()
			if err != nil {
				return nil, err
			}
			c.Other = e
			break
		}
		g, err := p.expr()
		if err != nil {
			return nil, err
		}
		if _, err := p.expect("->"); err != nil {
			return nil, err
		}
		b, err := p.expr()
		if err != nil {
			return nil, err
		}
		c.Arms = append(c.Arms, ast.CaseArm{Span: span(st.Pos, b.GetSpan().End), Guard: g, Body: b})
		if !p.accept("[]") {
			break
		}
	}
	c.Span = span(t.Pos, p.prevEnd())
	return c, nil
}

func (p *parser) letExpr() (ast.Expr, error) {
	t := p.next()
	l := &ast.Let{}
	for !p.is("IN") {
		if p.peek().Kind == lexer.EOF {
			return nil, p.errAt(p.peek(), "expected IN")
		}
		var u ast.Unit
		var err error
		switch {
		case p.is("RECURSIVE"):
			u, err = p.unit()
		case p.is("INSTANCE"):
			u, err = p.instance()
		default:
			u, err = p.definition(false)
		}
		if err != nil {
			return nil, err
		}
		l.Defs = append(l.Defs, u)
	}
	p.i++
	body, err := p.expr()
	if err != nil {
		return nil, err
	}
	l.Body = body
	l.Span = span(t.Pos, body.GetSpan().End)
	return l, nil
}

func (p *parser) junction() (ast.Expr, error) {
	first := p.peek()
	col := first.Pos.Col
	j := &ast.Junction{Op: first.Text}
	saved := p.fence
	for {
		t := p.raw()
		if !(t.Kind == lexer.Op && t.Text == j.Op && t.Pos.Col == col) || p.hidden(t) {
			break
		}
		p.i++
		p.fence = col
		e, err := p.expr()
		p.fence = saved
		if err != nil {
			return nil, err
		}
		j.Items = append(j.Items, e)
	}
	j.Span = span(first.Pos, p.prevEnd())
	return j, nil
}

// bound parses one "x \in S", "<<x, y>> \in S", or "x" (unbounded).
func (p *parser) bound() (ast.Bound, error) {
	t := p.peek()
	b := ast.Bound{}
	if p.accept("<<") {
		b.Tuple = true
		for {
			id, err := p.ident()
			if err != nil {
				return b, err
			}
			b.Names = append(b.Names, id.Text)
			if !p.accept(",") {
				break
			}
		}
		if _, err := p.expect(">>"); err != nil {
			return b, err
		}
	} else {
		id, err := p.ident()
		if err != nil {
			return b, err
		}
		b.Names = []string{id.Text}
	}
	if p.accept(`\in`) {
		s, err := p.expr()
		if err != nil {
			return b, err
		}
		b.Set = s
	}
	b.Span = span(t.Pos, p.prevEnd())
	return b, nil
}

// bounds parses "x, y \in S, <<a, b>> \in T, z \in U" (needSet: every name must be bounded).
func (p *parser) bounds(needSet bool) ([]ast.Bound, error) {
	var out []ast.Bound
	var pending []string
	var pendingStart lexer.Pos
	for {
		t := p.peek()
		if t.Kind == lexer.Op && t.Text == "<<" {
			if len(pending) > 0 {
				return nil, p.errAt(t, "expected \\in")
			}
			b, err := p.bound()
			if err != nil {
				return nil, err
			}
			if b.Set == nil {
				return nil, p.errAt(t, "a tuple of identifiers needs \\in")
			}
			out = append(out, b)
		} else {
			id, err := p.ident()
			if err != nil {
				return nil, err
			}
			if len(pending) == 0 {
				pendingStart = id.Pos
			}
			pending = append(pending, id.Text)
			if p.accept(`\in`) {
				s, err := p.expr()
				if err != nil {
					return nil, err
				}
				out = append(out, ast.Bound{Span: span(pendingStart, p.prevEnd()), Names: pending, Set: s})
				pending = nil
			}
		}
		if !p.accept(",") {
			break
		}
	}
	if len(pending) > 0 {
		if needSet || len(out) > 0 {
			return nil, p.errAt(p.peek(), "expected \\in")
		}
		out = append(out, ast.Bound{Span: span(pendingStart, p.prevEnd()), Names: pending})
	}
	return out, nil
}

func (p *parser) setExpr() (ast.Expr, error) {
	t := p.next()
	saved := p.fence
	p.fence = 0
	defer func() { p.fence = saved }()
	if p.is("}") {
		e := p.next()
		return &ast.SetEnum{Span: span(t.Pos, e.End)}, nil
	}
	// {x \in S : P} and {<<x, y>> \in S : P}
	mark := p.i
	if b, ok := p.tryFilterBound(); ok {
		pred, err := p.expr()
		if err != nil {
			return nil, err
		}
		end, err := p.expect("}")
		if err != nil {
			return nil, err
		}
		return &ast.SetFilter{Span: span(t.Pos, end.End), Bound: b, Pred: pred}, nil
	}
	p.i = mark
	first, err := p.expr()
	if err != nil {
		return nil, err
	}
	if p.accept(":") {
		bounds, err := p.bounds(true)
		if err != nil {
			return nil, err
		}
		end, err := p.expect("}")
		if err != nil {
			return nil, err
		}
		return &ast.SetMap{Span: span(t.Pos, end.End), Elem: first, Bounds: bounds}, nil
	}
	elems := []ast.Expr{first}
	for p.accept(",") {
		e, err := p.expr()
		if err != nil {
			return nil, err
		}
		elems = append(elems, e)
	}
	end, err := p.expect("}")
	if err != nil {
		return nil, err
	}
	return &ast.SetEnum{Span: span(t.Pos, end.End), Elems: elems}, nil
}

// tryFilterBound parses "x \in S :" or "<<x, y>> \in S :" and reports success.
func (p *parser) tryFilterBound() (ast.Bound, bool) {
	t := p.peek()
	if !(t.Kind == lexer.Ident && p.isAt(1, `\in`)) && !(t.Kind == lexer.Op && t.Text == "<<") {
		return ast.Bound{}, false
	}
	b, err := p.bound()
	if err != nil || b.Set == nil || !p.accept(":") {
		return ast.Bound{}, false
	}
	return b, true
}

func (p *parser) bracketExpr() (ast.Expr, error) {
	t := p.next()
	saved := p.fence
	p.fence = 0
	defer func() { p.fence = saved }()
	// [a |-> e, ...] and [a : S, ...]
	if id := p.peek(); id.Kind == lexer.Ident && (p.isAt(1, "|->") || p.isAt(1, ":")) {
		set := p.isAt(1, ":")
		var fields []ast.Field
		for {
			f, err := p.ident()
			if err != nil {
				return nil, err
			}
			if set {
				_, err = p.expect(":")
			} else {
				_, err = p.expect("|->")
			}
			if err != nil {
				return nil, err
			}
			e, err := p.expr()
			if err != nil {
				return nil, err
			}
			fields = append(fields, ast.Field{Span: span(f.Pos, p.prevEnd()), Name: f.Text, Expr: e})
			if !p.accept(",") {
				break
			}
		}
		end, err := p.expect("]")
		if err != nil {
			return nil, err
		}
		if set {
			return &ast.RecordSet{Span: span(t.Pos, end.End), Fields: fields}, nil
		}
		return &ast.Record{Span: span(t.Pos, end.End), Fields: fields}, nil
	}
	// [x \in S, ... |-> e]
	mark := p.i
	if b, err := p.bounds(true); err == nil && p.is("|->") {
		p.i++
		body, err := p.expr()
		if err != nil {
			return nil, err
		}
		end, err := p.expect("]")
		if err != nil {
			return nil, err
		}
		return &ast.FuncCons{Span: span(t.Pos, end.End), Bounds: b, Body: body}, nil
	}
	p.i = mark
	e, err := p.expr()
	if err != nil {
		return nil, err
	}
	switch {
	case p.accept("->"):
		r, err := p.expr()
		if err != nil {
			return nil, err
		}
		end, err := p.expect("]")
		if err != nil {
			return nil, err
		}
		return &ast.FuncSet{Span: span(t.Pos, end.End), Dom: e, Rng: r}, nil
	case p.accept("EXCEPT"):
		ex := &ast.Except{Fn: e}
		for {
			st, err := p.expect("!")
			if err != nil {
				return nil, err
			}
			p.i--
			var path []ast.ExceptPath
			for p.accept("!") {
				for {
					if p.accept(".") {
						f, err := p.ident()
						if err != nil {
							return nil, err
						}
						path = append(path, ast.ExceptPath{Field: f.Text})
					} else if p.accept("[") {
						args, err := p.exprList("]")
						if err != nil {
							return nil, err
						}
						path = append(path, ast.ExceptPath{Args: args})
					} else {
						break
					}
				}
			}
			if len(path) == 0 {
				return nil, p.errAt(p.peek(), "expected [ or . after !")
			}
			if _, err := p.expect("="); err != nil {
				return nil, err
			}
			v, err := p.expr()
			if err != nil {
				return nil, err
			}
			ex.Updates = append(ex.Updates, ast.ExceptUpdate{Span: span(st.Pos, p.prevEnd()), Path: path, Val: v})
			if !p.accept(",") {
				break
			}
		}
		end, err := p.expect("]")
		if err != nil {
			return nil, err
		}
		ex.Span = span(t.Pos, end.End)
		return ex, nil
	}
	if _, err := p.expect("]"); err != nil {
		return nil, err
	}
	if !p.is("_") {
		return nil, p.errAt(p.peek(), "expected _ after [A]")
	}
	p.i++
	p.fence = saved
	sub, err := p.subscript()
	if err != nil {
		return nil, err
	}
	return &ast.ActionSub{Span: span(t.Pos, p.prevEnd()), Box: true, Action: e, Sub: sub}, nil
}

// startOf is where an operator application whose first operand is e starts: TLC locates it
// at the operand itself, inside any parentheses.
func startOf(e ast.Expr) lexer.Pos {
	for {
		p, ok := e.(*ast.Paren)
		if !ok {
			return e.GetSpan().Start
		}
		e = p.X
	}
}
