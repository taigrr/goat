// Package ast defines the syntax tree of TLA+ modules.
package ast

import "github.com/taigrr/everystate-go/tla/lexer"

// Span is a source range; End is the last rune (inclusive), as TLC reports it.
type Span struct {
	Start, End lexer.Pos
}

// Node is any syntax tree node.
type Node interface{ GetSpan() Span }

func (s Span) GetSpan() Span { return s }

// Module is a parsed TLA+ module.
type Module struct {
	Span
	Name    string
	Extends []string
	Units   []Unit
}

// Unit is a top-level module element.
type Unit interface {
	Node
	unit()
}

// OpDecl declares a constant (or operator parameter) with an arity (0 for plain identifiers).
type OpDecl struct {
	Span
	Name  string
	Arity int
}

// Constants is a CONSTANT(S) declaration.
type Constants struct {
	Span
	Decls []OpDecl
}

// Variables is a VARIABLE(S) declaration.
type Variables struct {
	Span
	Names []OpDecl
}

// OpDef is an operator definition: Name(params) == Body.
type OpDef struct {
	Span
	Name   string
	Params []OpDecl
	Body   Expr
	Local  bool
	// Fix is "" for an ordinary definition, or "prefix"/"infix"/"postfix".
	Fix string
}

// FuncDef is a function definition: Name[bounds] == Body.
type FuncDef struct {
	Span
	Name   string
	Bounds []Bound
	Body   Expr
	Local  bool
}

// Instance is INSTANCE M WITH subs; as a unit, possibly named (Name(params) == INSTANCE ...).
type Instance struct {
	Span
	Name   string // "" for an unnamed instance
	Params []OpDecl
	Module string
	Subs   []Subst
	Local  bool
}

// Subst is one "param <- expr" of an INSTANCE.
type Subst struct {
	Span
	Name string
	Expr Expr
}

// Assume is ASSUME/ASSUMPTION/AXIOM [Name ==] Expr.
type Assume struct {
	Span
	Name string
	Expr Expr
	Kind string
}

// Theorem is THEOREM/LEMMA/... [Name ==] Expr; proofs are skipped.
type Theorem struct {
	Span
	Name string
	Expr Expr
}

// Recursive declares operators defined later (RECURSIVE F(_)).
type Recursive struct {
	Span
	Decls []OpDecl
}

// SubModule is a module nested in another.
type SubModule struct {
	Module *Module
}

func (*Constants) unit()           {}
func (*Variables) unit()           {}
func (*OpDef) unit()               {}
func (*FuncDef) unit()             {}
func (*Instance) unit()            {}
func (*Assume) unit()              {}
func (*Theorem) unit()             {}
func (*Recursive) unit()           {}
func (*SubModule) unit()           {}
func (s *SubModule) GetSpan() Span { return s.Module.Span }

// Expr is an expression.
type Expr interface {
	Node
	expr()
}

// Name is a reference to an identifier, possibly through instances (I!J!x).
type Name struct {
	Span
	Name string
}

// Apply applies an operator to arguments: built-in symbolic operators (Op is their canonical
// spelling, e.g. `\cup`, `-.` for prefix minus, `'` for prime), keyword operators (`SUBSET`,
// `DOMAIN`, `ENABLED`, `UNCHANGED`, `UNION`, `[]`, `<>`), and user operators called by name.
type Apply struct {
	Span
	Op   string
	Args []Expr
	// OpSpan locates the operator token(s).
	OpSpan Span
}

// Qualified is I!Op or I(args)!Op(args) — a reference into an instance or a subexpression selector.
type Qualified struct {
	Span
	Path []PathElem
}

// PathElem is one step of a Qualified reference.
type PathElem struct {
	Name string // identifier, or a selector such as "1", ":", "<<", ">>", "@"
	Args []Expr
	Span Span
}

// Num is a numeric literal.
type Num struct {
	Span
	Text string
}

// Str is a string literal.
type Str struct {
	Span
	Value string
}

// Bool is TRUE or FALSE.
type Bool struct {
	Span
	Value bool
}

// Keyword sets: BOOLEAN, STRING.
type Builtin struct {
	Span
	Name string
}

// At is @ inside EXCEPT.
type At struct{ Span }

// Tuple is <<a, b, ...>>.
type Tuple struct {
	Span
	Elems []Expr
}

// SetEnum is {a, b, ...}.
type SetEnum struct {
	Span
	Elems []Expr
}

// Bound is "x, y \in S" or "<<x, y>> \in S" (Tuple=true), or unbounded names (Set == nil).
type Bound struct {
	Span
	Names []string
	Tuple bool
	Set   Expr
}

// SetFilter is {x \in S : P}.
type SetFilter struct {
	Span
	Bound Bound
	Pred  Expr
}

// SetMap is {e : x \in S, ...}.
type SetMap struct {
	Span
	Elem   Expr
	Bounds []Bound
}

// FuncCons is [x \in S |-> e].
type FuncCons struct {
	Span
	Bounds []Bound
	Body   Expr
}

// FuncSet is [S -> T].
type FuncSet struct {
	Span
	Dom, Rng Expr
}

// Field is one "name |-> e" or "name : S".
type Field struct {
	Span
	Name string
	Expr Expr
}

// Record is [a |-> e, ...].
type Record struct {
	Span
	Fields []Field
}

// RecordSet is [a : S, ...].
type RecordSet struct {
	Span
	Fields []Field
}

// ExceptPath is one selector of an EXCEPT update: ![e] (Field "") or !.name.
type ExceptPath struct {
	Field string
	Args  []Expr
}

// ExceptUpdate is one "!path = e".
type ExceptUpdate struct {
	Span
	Path []ExceptPath
	Val  Expr
}

// Except is [f EXCEPT !... = e, ...].
type Except struct {
	Span
	Fn      Expr
	Updates []ExceptUpdate
}

// FuncApp is f[a, b].
type FuncApp struct {
	Span
	Fn   Expr
	Args []Expr
}

// Dot is r.field.
type Dot struct {
	Span
	Rec   Expr
	Field string
}

// If is IF c THEN a ELSE b.
type If struct {
	Span
	Cond, Then, Else Expr
}

// CaseArm is one "p -> e".
type CaseArm struct {
	Span
	Guard, Body Expr
}

// Case is CASE arms [] OTHER -> e.
type Case struct {
	Span
	Arms  []CaseArm
	Other Expr
}

// Let is LET defs IN body.
type Let struct {
	Span
	Defs []Unit
	Body Expr
}

// Quant is \A, \E, \AA or \EE.
type Quant struct {
	Span
	Op     string
	Bounds []Bound
	Body   Expr
}

// Choose is CHOOSE x \in S : P.
type Choose struct {
	Span
	Bound Bound
	Body  Expr
}

// Junction is a bulleted /\ or \/ list.
type Junction struct {
	Span
	Op    string
	Items []Expr
}

// ActionSub is [A]_v (Box) or <<A>>_v.
type ActionSub struct {
	Span
	Box    bool
	Action Expr
	Sub    Expr
}

// Fair is WF_v(A) or SF_v(A).
type Fair struct {
	Span
	Strong bool
	Sub    Expr
	Action Expr
}

// Lambda is LAMBDA x, y : e.
type Lambda struct {
	Span
	Params []string
	Body   Expr
}

// Label is lab(x, y) :: e.
type Label struct {
	Span
	Name   string
	Params []string
	Body   Expr
}

// Paren is a parenthesized expression (kept for printing and spans).
type Paren struct {
	Span
	X Expr
}

// OpRef passes a built-in operator as an argument, e.g. F(+) or F(\cup).
type OpRef struct {
	Span
	Op string
}

func (*Name) expr()      {}
func (*Apply) expr()     {}
func (*Qualified) expr() {}
func (*Num) expr()       {}
func (*Str) expr()       {}
func (*Bool) expr()      {}
func (*Builtin) expr()   {}
func (*At) expr()        {}
func (*Tuple) expr()     {}
func (*SetEnum) expr()   {}
func (*SetFilter) expr() {}
func (*SetMap) expr()    {}
func (*FuncCons) expr()  {}
func (*FuncSet) expr()   {}
func (*Record) expr()    {}
func (*RecordSet) expr() {}
func (*Except) expr()    {}
func (*FuncApp) expr()   {}
func (*Dot) expr()       {}
func (*If) expr()        {}
func (*Case) expr()      {}
func (*Let) expr()       {}
func (*Quant) expr()     {}
func (*Choose) expr()    {}
func (*Junction) expr()  {}
func (*ActionSub) expr() {}
func (*Fair) expr()      {}
func (*Lambda) expr()    {}
func (*Label) expr()     {}
func (*Paren) expr()     {}
func (*OpRef) expr()     {}
