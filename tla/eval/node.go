// Package eval loads TLA+ specifications, compiles their definitions and evaluates
// expressions, initial predicates and next-state actions.
package eval

import (
	"fmt"
	"sync/atomic"

	"github.com/taigrr/goat/tla/ast"
	"github.com/taigrr/goat/tla/value"
)

// Level of an expression: constant, state, action, temporal.
const (
	LConst = iota
	LState
	LAction
	LTemporal
)

// Node is a compiled expression.
type Node interface {
	span() ast.Span
	level() int
	eval(env *Env, c *Ctx) value.Value
}

type base struct {
	sp  ast.Span
	lvl int
	// mod is the module the expression is written in ("" when unknown).
	mod string
}

func (b *base) span() ast.Span     { return b.sp }
func (b *base) level() int         { return b.lvl }
func (b *base) module() string     { return b.mod }
func (b *base) setModule(m string) { b.mod = m }

type moduled interface {
	module() string
	setModule(string)
}

// nodeLoc is where TLC says an expression is: its span and module.
func nodeLoc(n Node) string {
	mod := "?"
	if m, ok := n.(moduled); ok && m.module() != "" {
		mod = m.module()
	}
	return SpanString(n.span(), mod)
}

// failAt raises an evaluation error located at n.
func failAt(n Node, format string, a ...any) {
	panic(&value.Error{Msg: fmt.Sprintf(format, a...), Loc: nodeLoc(n)})
}

// Env is a chain of binding frames.
type Env struct {
	vals []value.Value
	up   *Env
}

func (e *Env) at(up, idx int) value.Value {
	for ; up > 0; up-- {
		e = e.up
	}
	return e.vals[idx]
}

func (e *Env) frame(up int) *Env {
	for ; up > 0; up-- {
		e = e.up
	}
	return e
}

func push(env *Env, vals ...value.Value) *Env { return &Env{vals: vals, up: env} }

// thunk is a lazily evaluated argument or LET definition (call by name).
type thunk struct {
	n   Node
	env *Env
	ctx *Ctx
	val value.Value
}

func (*thunk) Kind() value.Kind { return 255 }

func (t *thunk) force(c *Ctx) value.Value {
	if t.val != nil && (t.n.level() == LConst || t.ctx == c) {
		return t.val
	}
	v := eval(t.n, t.env, c)
	t.val, t.ctx = v, c
	return v
}

// --- node kinds ---

type nLit struct {
	base
	v value.Value
}

type nVar struct {
	base
	idx  int
	name string
}

type nPrime struct {
	base
	x Node
}

type nLocal struct {
	base
	up, idx int
	name    string
}

// nDef is a reference to a zero-arity definition.
type nDef struct {
	base
	d *Def
}

// nCall applies a user-defined operator.
type nCall struct {
	base
	d    *Def
	args []Node
}

// nCallLocal applies an operator held in a frame slot (parameter, LET definition, LAMBDA).
type nCallLocal struct {
	base
	up, idx int
	name    string
	args    []Node
}

// nLetRef references a LET definition with no parameters.
type nLetRef struct {
	base
	up, idx int
	def     *letDef
}

type nBuiltin struct {
	base
	name string
	fn   builtinFn
	args []Node
}

type nIf struct {
	base
	c, a, b Node
}

type nCase struct {
	base
	guards, bodies []Node
	other          Node
}

type letDef struct {
	name   string
	params []ast.OpDecl
	body   Node
	isFunc bool
	bounds []cBound
}

type nLet struct {
	base
	defs []*letDef
	body Node
}

// cBound is a compiled bound: names bound to elements of set (each name its own slot,
// or one tuple pattern destructured into len(names) slots).
type cBound struct {
	names []string
	tuple bool
	set   Node // nil for unbounded
}

type nQuant struct {
	base
	exists bool
	bounds []cBound
	body   Node
}

type nChoose struct {
	base
	bound cBound
	body  Node
}

type nSetEnum struct {
	base
	elems []Node
}

type nSetFilter struct {
	base
	bound cBound
	pred  Node
}

type nSetMap struct {
	base
	elem   Node
	bounds []cBound
}

type nDomain struct {
	base
	arg Node
}

type nFuncCons struct {
	base
	bounds []cBound
	body   Node
}

type nFuncSet struct {
	base
	dom, rng Node
}

type nRecord struct {
	base
	names []value.Str
	vals  []Node
}

type nRecordSet struct {
	base
	names []value.Str
	sets  []Node
}

type exceptPath struct {
	field value.Str
	isRec bool
	args  []Node
}

type nExcept struct {
	base
	fn    Node
	paths [][]exceptPath
	vals  []Node // evaluated with @ in a frame slot
}

type nFuncApp struct {
	base
	fn   Node
	args []Node
}

type nDot struct {
	base
	rec   Node
	field value.Str
}

type nTuple struct {
	base
	elems []Node
}

type nAnd struct {
	base
	items []Node
}

type nOr struct {
	base
	items []Node
}

type nNot struct {
	base
	x Node
}

type nImplies struct {
	base
	a, b Node
}

type nEquiv struct {
	base
	a, b Node
}

type nEq struct {
	base
	a, b Node
	neg  bool
}

type nIn struct {
	base
	x, s Node
	neg  bool
}

type nUnchanged struct {
	base
	x Node
	uc
}

// uc caches the variables of an UNCHANGED operand (0 unknown, 1 variables, 2 not variables).
type uc struct {
	state atomic.Int32
	vars  atomic.Pointer[[]int]
}

type nEnabled struct {
	base
	x Node
}

type nActionSub struct {
	base
	uc
	box       bool
	action    Node
	sub       Node
	subSource ast.Expr
}

type nFair struct {
	base
	strong bool
	sub    Node
	action Node
}

// temporal operators: [], <>, ~>, \AA, \EE (the latter unsupported).
type nTemporal struct {
	base
	op   string
	args []Node
}

type nLambda struct {
	base
	params []string
	body   Node
}

type nLabel struct {
	base
	x Node
}

// nOpRef is a reference to an operator used as a value.
type nOpRef struct {
	base
	op func(env *Env) value.Value
}

// nRecFunc is a recursive function definition's value.
type nRecFunc struct {
	base
	d *Def
}

// nConst is a closed constant expression, evaluated at most once.
type nConst struct {
	base
	x     Node
	cache atomic.Pointer[value.Value]
}

// nInstArg is a substitution of a parameterized instance: evaluated with the instance's
// arguments (pushed by the nInstCall that entered the instance).
type nInstArg struct {
	base
	inst int
	x    Node
}

// nInstCall is P(args)!..., evaluating body with the instance arguments.
type nInstCall struct {
	base
	inst, nparams int
	args          []Node
	body          Node
}
