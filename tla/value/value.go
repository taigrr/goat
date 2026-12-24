// Package value implements TLA+ values as TLC represents them: their order, equality,
// fingerprints and printed form.
package value

import (
	"fmt"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
)

// Value is a TLA+ value.
type Value interface {
	// Kind is the value's kind.
	Kind() Kind
}

// Kind classifies values.
type Kind uint8

const (
	KBool Kind = iota
	KInt
	KStr
	KModel
	KSet // explicit, normalized set
	KTuple
	KRecord
	KFunc
	KInterval
	KSubset
	KProduct
	KFuncSet
	KRecordSet
	KSeqSet
	KNamedSet // Nat, Int, STRING, Real
	KLazySet  // a set described by a predicate or a map (enumerated on demand)
	KUnionSet
	KOpVal // an operator passed as a value (LAMBDA, higher-order arguments)
)

// IsSet reports whether v is a set of any representation.
func IsSet(v Value) bool {
	switch v.Kind() {
	case KSet, KInterval, KSubset, KProduct, KFuncSet, KRecordSet, KSeqSet, KNamedSet, KLazySet, KUnionSet:
		return true
	}
	return false
}

// IsFcn reports whether v is a function (tuple, record or general function).
func IsFcn(v Value) bool {
	switch v.Kind() {
	case KTuple, KRecord, KFunc:
		return true
	}
	return false
}

// Bool is TRUE or FALSE.
type Bool bool

func (Bool) Kind() Kind { return KBool }

// Int is an integer.
type Int int64

func (Int) Kind() Kind { return KInt }

// --- interned strings ---

// Str is an interned string; strings are ordered by the order they were first interned,
// as TLC orders its unique strings.
type Str uint32

func (Str) Kind() Kind { return KStr }

// Text returns the string's contents.
func (s Str) Text() string { return intern.text(s) }

// Model is a model value; it shares the string table for its name.
type Model uint32

func (Model) Kind() Kind { return KModel }

// Name returns the model value's name.
func (m Model) Name() string { return intern.text(Str(m)) }

type internTable struct {
	mu    sync.RWMutex
	ids   map[string]Str
	texts []string
}

var intern = &internTable{ids: map[string]Str{}}

// Intern returns the unique string for s, assigning the next id if it is new.
func Intern(s string) Str {
	intern.mu.RLock()
	id, ok := intern.ids[s]
	intern.mu.RUnlock()
	if ok {
		return id
	}
	if frozen.Load() {
		panic(ErrNewString)
	}
	intern.mu.Lock()
	defer intern.mu.Unlock()
	if id, ok := intern.ids[s]; ok {
		return id
	}
	id = Str(len(intern.texts))
	intern.ids[s] = id
	intern.texts = append(intern.texts, s)
	return id
}

// Interned reports whether s has been interned, without interning it.
func Interned(s string) bool {
	intern.mu.RLock()
	defer intern.mu.RUnlock()
	_, ok := intern.ids[s]
	return ok
}

// InternCount is the number of interned strings.
func InternCount() int {
	intern.mu.RLock()
	defer intern.mu.RUnlock()
	return len(intern.texts)
}

func (t *internTable) text(s Str) string {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.texts[s]
}

// ResetIntern clears the string table (between independent checks in one process).
func ResetIntern() {
	intern.mu.Lock()
	intern.ids = map[string]Str{}
	intern.texts = nil
	intern.mu.Unlock()
}

// --- composite values ---

// Set is an explicit set; Elems are sorted by Compare and distinct.
type Set struct {
	Elems []Value
}

func (*Set) Kind() Kind { return KSet }

// Tuple is a sequence <<a, b, ...>> (a function with domain 1..n).
type Tuple struct {
	Elems []Value
}

func (*Tuple) Kind() Kind { return KTuple }

// Record is a function from strings; Names are sorted by Str order.
type Record struct {
	Names []Str
	Vals  []Value
}

func (*Record) Kind() Kind { return KRecord }

// Func is a function with an explicit domain; Keys are sorted and distinct. A function whose
// domain is 1..n is always a Tuple, and one whose domain is a nonempty set of strings a Record.
type Func struct {
	Keys []Value
	Vals []Value
}

func (*Func) Kind() Kind { return KFunc }

// Interval is lo..hi.
type Interval struct{ Lo, Hi int64 }

func (*Interval) Kind() Kind { return KInterval }

// Subset is SUBSET Base.
type Subset struct{ Base Value }

func (*Subset) Kind() Kind { return KSubset }

// Product is S1 \X S2 \X ...
type Product struct{ Sets []Value }

func (*Product) Kind() Kind { return KProduct }

// FuncSet is [Dom -> Rng].
type FuncSet struct {
	Dom, Rng Value
	// Bad, when set, is the error enumerating the set raises (a component is not a set).
	Bad *Error
}

func (*FuncSet) Kind() Kind { return KFuncSet }

// RecordSet is [a : S, b : T]; Names are sorted.
type RecordSet struct {
	Names []Str
	Sets  []Value
	Bad   *Error
}

func (*RecordSet) Kind() Kind { return KRecordSet }

// SeqSet is Seq(Base).
type SeqSet struct{ Base Value }

func (*SeqSet) Kind() Kind { return KSeqSet }

// NamedSet is one of the infinite built-in sets.
type NamedSet struct{ Name string }

func (*NamedSet) Kind() Kind { return KNamedSet }

var (
	Nat       = &NamedSet{"Nat"}
	IntSet    = &NamedSet{"Int"}
	StringSet = &NamedSet{"STRING"}
	Real      = &NamedSet{"Real"}
)

// LazySet is a set computed on demand (e.g. a filter whose value TLC keeps lazy).
type LazySet struct {
	once  sync.Once
	force func() *Set
	set   *Set
	// Member, when set, tests membership without enumerating.
	Member func(Value) bool
	// Print, when set, is the printed form while not enumerated.
	Print func() string
}

func (*LazySet) Kind() Kind { return KLazySet }

// NewLazySet makes a lazy set from an enumerator.
func NewLazySet(force func() *Set) *LazySet { return &LazySet{force: force} }

// Force enumerates the set.
func (l *LazySet) Force() *Set {
	if l.force == nil {
		Fail("Attempted to enumerate a set of the form {x \\in S : P} where S is infinite.")
	}
	l.once.Do(func() { l.set = l.force() })
	return l.set
}

// UnionSet is UNION of a set of sets, or a binary union, kept lazy for membership.
type UnionSet struct{ Sets []Value }

func (*UnionSet) Kind() Kind { return KUnionSet }

// OpVal is an operator used as a value (an argument of a higher-order operator).
type OpVal struct {
	Name  string
	Arity int
	Call  func(ctx any, args []Value) Value
	// Impl carries the evaluator's representation (for enumerating actions through it).
	Impl any
}

func (*OpVal) Kind() Kind { return KOpVal }

// --- errors ---

// Error is an evaluation error raised by value operations; evaluators recover it.
type Error struct {
	Msg string
	// Loc, when set, is the location of the expression the error is about.
	Loc string
}

func (e *Error) Error() string { return e.Msg }

// Located is the message with its location, as TLC prints it for errors in states.
func (e *Error) Located() string {
	if e.Loc == "" {
		return e.Msg
	}
	return e.Msg + "\n(evaluating the expression at " + e.Loc + ")"
}

// Fail raises an evaluation error.
func Fail(format string, a ...any) {
	panic(&Error{Msg: fmt.Sprintf(format, a...)})
}

// --- printing ---

// String prints v as TLC does.
func String(v Value) string {
	var sb strings.Builder
	Write(&sb, v)
	return sb.String()
}

// QuoteString renders a string literal as TLC prints it.
func QuoteString(s string) string {
	var sb strings.Builder
	quote(&sb, s)
	return sb.String()
}

func quote(sb *strings.Builder, s string) {
	sb.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"':
			sb.WriteString(`\"`)
		case '\\':
			sb.WriteString(`\\`)
		case '\n':
			sb.WriteString(`\n`)
		case '\t':
			sb.WriteString(`\t`)
		case '\r':
			sb.WriteString(`\r`)
		case '\f':
			sb.WriteString(`\f`)
		default:
			sb.WriteRune(r)
		}
	}
	sb.WriteByte('"')
}

func writeElems(sb *strings.Builder, es []Value) {
	for i, e := range es {
		if i > 0 {
			sb.WriteString(", ")
		}
		Write(sb, e)
	}
}

// Write prints v into sb.
func Write(sb *strings.Builder, v Value) {
	switch x := v.(type) {
	case Bool:
		if x {
			sb.WriteString("TRUE")
		} else {
			sb.WriteString("FALSE")
		}
	case Int:
		sb.WriteString(strconv.FormatInt(int64(x), 10))
	case Str:
		quote(sb, x.Text())
	case Model:
		sb.WriteString(x.Name())
	case *Set:
		sb.WriteByte('{')
		writeElems(sb, x.Elems)
		sb.WriteByte('}')
	case *Tuple:
		sb.WriteString("<<")
		writeElems(sb, x.Elems)
		sb.WriteString(">>")
	case *Record:
		sb.WriteByte('[')
		for i, n := range x.Names {
			if i > 0 {
				sb.WriteString(", ")
			}
			sb.WriteString(n.Text())
			sb.WriteString(" |-> ")
			Write(sb, x.Vals[i])
		}
		sb.WriteByte(']')
	case *Func:
		if len(x.Keys) == 0 {
			sb.WriteString("<<>>")
			return
		}
		sb.WriteByte('(')
		for i, k := range x.Keys {
			if i > 0 {
				sb.WriteString(" @@ ")
			}
			Write(sb, k)
			sb.WriteString(" :> ")
			Write(sb, x.Vals[i])
		}
		sb.WriteByte(')')
	case *Interval:
		sb.WriteString(strconv.FormatInt(x.Lo, 10))
		sb.WriteString("..")
		sb.WriteString(strconv.FormatInt(x.Hi, 10))
	case *Subset:
		sb.WriteString("SUBSET ")
		Write(sb, x.Base)
	case *Product:
		sb.WriteByte('(')
		for i, s := range x.Sets {
			if i > 0 {
				sb.WriteString(` \X `)
			}
			Write(sb, s)
		}
		sb.WriteByte(')')
	case *FuncSet:
		sb.WriteByte('[')
		Write(sb, x.Dom)
		sb.WriteString(" -> ")
		Write(sb, x.Rng)
		sb.WriteByte(']')
	case *RecordSet:
		sb.WriteByte('[')
		for i, n := range x.Names {
			if i > 0 {
				sb.WriteString(", ")
			}
			sb.WriteString(n.Text())
			sb.WriteString(": ")
			Write(sb, x.Sets[i])
		}
		sb.WriteByte(']')
	case *SeqSet:
		sb.WriteString("Seq(")
		Write(sb, x.Base)
		sb.WriteByte(')')
	case *NamedSet:
		sb.WriteString(x.Name)
	case *LazySet:
		if x.Print != nil && x.set == nil {
			sb.WriteString(x.Print())
			return
		}
		Write(sb, x.Force())
	case *UnionSet:
		Write(sb, Enumerate(x))
	case *OpVal:
		sb.WriteString(x.Name)
	case *LazyFunc:
		Write(sb, x.Force())
	default:
		fmt.Fprintf(sb, "<?%T>", v)
	}
}

// TypeName describes v's kind in error messages ("the integer 1").
func TypeName(v Value) string {
	switch v.Kind() {
	case KBool:
		return "boolean " + String(v)
	case KInt:
		return "integer " + String(v)
	case KStr:
		return "string " + String(v)
	case KModel:
		return "model value " + String(v)
	case KTuple:
		return "tuple " + String(v)
	case KRecord:
		return "record " + String(v)
	case KFunc:
		return "function " + String(v)
	}
	if IsSet(v) {
		return "set " + String(v)
	}
	return String(v)
}

// ErrNewString is raised when a new string would be interned while interning is frozen (in
// parallel workers, whose interning order would not be deterministic).
var ErrNewString = &Error{Msg: "new string while interning is frozen"}

var frozen atomic.Bool

// SetFrozen freezes or thaws the string table.
func SetFrozen(f bool) { frozen.Store(f) }
