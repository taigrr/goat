package value

import "sync"

// LazyFunc is a function whose values are computed on demand, as for a recursive function
// definition f[x \in S] == ... f[...] ...
type LazyFunc struct {
	Dom  Value
	Fn   func(Value) Value
	mu   sync.Mutex
	full Value
	busy bool
}

func (*LazyFunc) Kind() Kind { return KFunc }

// Apply evaluates f[x].
func (f *LazyFunc) Apply(x Value) (Value, bool) {
	if !Member(x, f.Dom) {
		return nil, false
	}
	return f.Fn(x), true
}

// Force computes the whole function.
func (f *LazyFunc) Force() Value {
	f.mu.Lock()
	if f.full != nil {
		v := f.full
		f.mu.Unlock()
		return v
	}
	f.mu.Unlock()
	dom := Enumerate(f.Dom).Elems
	vals := make([]Value, len(dom))
	for i, k := range dom {
		vals[i] = f.Fn(k)
	}
	v := MakeFunc(dom, vals)
	f.mu.Lock()
	f.full = v
	f.mu.Unlock()
	return v
}

// Strict returns v with lazy functions computed.
func Strict(v Value) Value {
	if l, ok := v.(*LazyFunc); ok {
		return l.Force()
	}
	return v
}
