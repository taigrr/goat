// Package cfg parses TLC model configuration (.cfg) files.
package cfg

import (
	"fmt"
	"strconv"

	"github.com/taigrr/everystate-go/tla/lexer"
)

// ValueKind classifies a configuration value.
type ValueKind int

const (
	Int ValueKind = iota
	Str
	Bool
	ModelValue
	Set
	Tuple
)

// Value is a constant value written in a .cfg file.
type Value struct {
	Kind  ValueKind
	Int   int64
	Str   string // string contents, or the name of a model value
	Bool  bool
	Elems []Value
}

func (v Value) String() string {
	switch v.Kind {
	case Int:
		return strconv.FormatInt(v.Int, 10)
	case Str:
		return strconv.Quote(v.Str)
	case Bool:
		if v.Bool {
			return "TRUE"
		}
		return "FALSE"
	case ModelValue:
		return v.Str
	}
	open, close := "{", "}"
	if v.Kind == Tuple {
		open, close = "<<", ">>"
	}
	s := open
	for i, e := range v.Elems {
		if i > 0 {
			s += ", "
		}
		s += e.String()
	}
	return s + close
}

// Constant is one assignment in a CONSTANT section.
type Constant struct {
	Name   string
	Arity  int    // for operator constants: C(_, _) <- Op
	Value  *Value // "Name = value"
	Subst  string // "Name <- Def"
	Module string // "Name <- [Mod] Def"
	Pos    lexer.Pos
}

// Config is a parsed .cfg file.
type Config struct {
	Constants         []Constant
	Init, Next, Spec  string
	Invariants        []string
	Properties        []string
	Constraints       []string
	ActionConstraints []string
	Symmetry          string
	View              string
	Alias             string
	Postcondition     string
	CheckDeadlock     *bool
	// Order of the top-level sections as written (keyword names), for diagnostics.
	Sections []string
}

// Error is a configuration syntax error.
type Error struct {
	Pos lexer.Pos
	Msg string
}

func (e *Error) Error() string { return fmt.Sprintf("%s: %s", e.Pos, e.Msg) }

var sectionKeywords = map[string]string{
	"CONSTANT": "CONSTANT", "CONSTANTS": "CONSTANT",
	"INIT": "INIT", "NEXT": "NEXT", "SPECIFICATION": "SPECIFICATION",
	"INVARIANT": "INVARIANT", "INVARIANTS": "INVARIANT",
	"PROPERTY": "PROPERTY", "PROPERTIES": "PROPERTY",
	"CONSTRAINT": "CONSTRAINT", "CONSTRAINTS": "CONSTRAINT",
	"ACTION_CONSTRAINT": "ACTION_CONSTRAINT", "ACTION_CONSTRAINTS": "ACTION_CONSTRAINT",
	"SYMMETRY": "SYMMETRY", "VIEW": "VIEW", "ALIAS": "ALIAS", "POSTCONDITION": "POSTCONDITION",
	"CHECK_DEADLOCK": "CHECK_DEADLOCK",
}

// IsSection reports whether word starts a .cfg section.
func IsSection(word string) bool { _, ok := sectionKeywords[word]; return ok }

type parser struct {
	toks []lexer.Token
	i    int
}

func (p *parser) peek() lexer.Token { return p.toks[p.i] }
func (p *parser) next() lexer.Token {
	t := p.toks[p.i]
	if t.Kind != lexer.EOF {
		p.i++
	}
	return t
}

func (p *parser) atSection() bool {
	t := p.peek()
	return (t.Kind == lexer.Ident || t.Kind == lexer.Keyword) && IsSection(t.Text)
}

func (p *parser) errf(t lexer.Token, f string, a ...any) error {
	return &Error{Pos: t.Pos, Msg: fmt.Sprintf(f, a...)}
}

// Parse parses the text of a .cfg file.
func Parse(src string) (*Config, error) {
	toks, err := lexer.Tokenize(src)
	if err != nil {
		le := err.(*lexer.Error)
		return nil, &Error{Pos: le.Pos, Msg: le.Msg}
	}
	p := &parser{toks: toks}
	c := &Config{}
	for {
		t := p.next()
		if t.Kind == lexer.EOF {
			return c, nil
		}
		if t.Kind == lexer.Separator || t.Kind == lexer.ModuleEnd {
			continue
		}
		sec, ok := sectionKeywords[t.Text]
		if !ok || (t.Kind != lexer.Ident && t.Kind != lexer.Keyword) {
			return nil, p.errf(t, "unexpected %s", t)
		}
		c.Sections = append(c.Sections, sec)
		switch sec {
		case "CONSTANT":
			for !p.atSection() && p.peek().Kind != lexer.EOF {
				k, err := p.constant()
				if err != nil {
					return nil, err
				}
				c.Constants = append(c.Constants, k)
				if p.peek().Kind == lexer.Op && p.peek().Text == "," {
					p.next()
				}
			}
		case "CHECK_DEADLOCK":
			v := p.next()
			if v.Kind != lexer.Keyword || (v.Text != "TRUE" && v.Text != "FALSE") {
				return nil, p.errf(v, "CHECK_DEADLOCK expects TRUE or FALSE")
			}
			b := v.Text == "TRUE"
			c.CheckDeadlock = &b
		default:
			names, err := p.names()
			if err != nil {
				return nil, err
			}
			if len(names) == 0 {
				return nil, p.errf(p.peek(), "%s expects a name", t.Text)
			}
			switch sec {
			case "INIT":
				c.Init = names[len(names)-1]
			case "NEXT":
				c.Next = names[len(names)-1]
			case "SPECIFICATION":
				c.Spec = names[len(names)-1]
			case "INVARIANT":
				c.Invariants = append(c.Invariants, names...)
			case "PROPERTY":
				c.Properties = append(c.Properties, names...)
			case "CONSTRAINT":
				c.Constraints = append(c.Constraints, names...)
			case "ACTION_CONSTRAINT":
				c.ActionConstraints = append(c.ActionConstraints, names...)
			case "SYMMETRY":
				c.Symmetry = names[len(names)-1]
			case "VIEW":
				c.View = names[len(names)-1]
			case "ALIAS":
				c.Alias = names[len(names)-1]
			case "POSTCONDITION":
				c.Postcondition = names[len(names)-1]
			}
		}
	}
}

func (p *parser) names() ([]string, error) {
	var out []string
	for !p.atSection() {
		t := p.peek()
		if t.Kind != lexer.Ident {
			if t.Kind == lexer.Op && t.Text == "," {
				p.next()
				continue
			}
			break
		}
		p.next()
		out = append(out, t.Text)
	}
	return out, nil
}

func (p *parser) constant() (Constant, error) {
	t := p.next()
	if t.Kind != lexer.Ident {
		return Constant{}, p.errf(t, "expected a constant name but found %s", t)
	}
	k := Constant{Name: t.Text, Pos: t.Pos}
	if n := p.peek(); n.Kind == lexer.Op && n.Text == "(" {
		p.next()
		for {
			u := p.next()
			if u.Kind != lexer.Op || u.Text != "_" {
				return k, p.errf(u, "expected _")
			}
			k.Arity++
			if s := p.next(); s.Kind == lexer.Op && s.Text == ")" {
				break
			} else if s.Text != "," {
				return k, p.errf(s, "expected , or )")
			}
		}
	}
	op := p.next()
	switch {
	case op.Kind == lexer.Op && op.Text == "=":
		v, err := p.value()
		if err != nil {
			return k, err
		}
		k.Value = &v
	case op.Kind == lexer.Op && op.Text == "<-":
		if b := p.peek(); b.Kind == lexer.Op && b.Text == "[" {
			p.next()
			m := p.next()
			if m.Kind != lexer.Ident {
				return k, p.errf(m, "expected a module name")
			}
			k.Module = m.Text
			if e := p.next(); e.Kind != lexer.Op || e.Text != "]" {
				return k, p.errf(e, "expected ]")
			}
		}
		d := p.next()
		if d.Kind != lexer.Ident {
			return k, p.errf(d, "expected a definition name after <-")
		}
		k.Subst = d.Text
	default:
		return k, p.errf(op, "expected = or <- after %s", k.Name)
	}
	return k, nil
}

func (p *parser) value() (Value, error) {
	t := p.next()
	switch {
	case t.Kind == lexer.Number:
		n, err := strconv.ParseInt(t.Text, 10, 64)
		if err != nil {
			return Value{}, p.errf(t, "bad number %s", t.Text)
		}
		return Value{Kind: Int, Int: n}, nil
	case t.Kind == lexer.Op && t.Text == "-":
		v, err := p.value()
		if err != nil || v.Kind != Int {
			return Value{}, p.errf(t, "expected a number after -")
		}
		v.Int = -v.Int
		return v, nil
	case t.Kind == lexer.String:
		return Value{Kind: Str, Str: t.Str}, nil
	case t.Kind == lexer.Keyword && (t.Text == "TRUE" || t.Text == "FALSE"):
		return Value{Kind: Bool, Bool: t.Text == "TRUE"}, nil
	case t.Kind == lexer.Ident:
		return Value{Kind: ModelValue, Str: t.Text}, nil
	case t.Kind == lexer.Op && (t.Text == "{" || t.Text == "<<"):
		kind, close := Set, "}"
		if t.Text == "<<" {
			kind, close = Tuple, ">>"
		}
		v := Value{Kind: kind}
		if n := p.peek(); n.Kind == lexer.Op && n.Text == close {
			p.next()
			return v, nil
		}
		for {
			e, err := p.value()
			if err != nil {
				return v, err
			}
			v.Elems = append(v.Elems, e)
			s := p.next()
			if s.Kind == lexer.Op && s.Text == close {
				return v, nil
			}
			if s.Kind != lexer.Op || s.Text != "," {
				return v, p.errf(s, "expected , or %s", close)
			}
		}
	}
	return Value{}, p.errf(t, "unexpected %s in a constant value", t)
}
