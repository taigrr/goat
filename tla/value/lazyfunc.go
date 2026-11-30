package value

import "sync"

// LazyFunc is a function whose values are computed on demand, as for a recursive function
// definition f[x \in S] == ... f[...] ...
type LazyFunc struct {
	Dom  Value
	Fn   func(Value) Value
	mu   sync.Mutex
	full Value
	memo map[uint64][]memoEntry
}

type memoEntry struct{ k, v Value }

func (*LazyFunc) Kind() Kind { return KFunc }

// Apply evaluates f[x]; values are computed once (recursive definitions depend on it).
func (f *LazyFunc) Apply(x Value) (Value, bool) {
	if !Member(x, f.Dom) {
		return nil, false
	}
	h := FP(x)
	f.mu.Lock()
	for _, e := range f.memo[h] {
		if Equal(e.k, x) {
			f.mu.Unlock()
			return e.v, true
		}
	}
	f.mu.Unlock()
	v := f.Fn(x)
	f.mu.Lock()
	if f.memo == nil {
		f.memo = map[uint64][]memoEntry{}
	}
	f.memo[h] = append(f.memo[h], memoEntry{x, v})
	f.mu.Unlock()
	return v, true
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

// Permute replaces model values in v according to perm (for symmetry reduction).
func Permute(v Value, perm map[Model]Model) Value {
	switch x := v.(type) {
	case Model:
		if p, ok := perm[x]; ok {
			return p
		}
		return x
	case Bool, Int, Str:
		return v
	case *Tuple:
		out := make([]Value, len(x.Elems))
		for i, e := range x.Elems {
			out[i] = Permute(e, perm)
		}
		return &Tuple{Elems: out}
	case *Record:
		out := make([]Value, len(x.Vals))
		for i, e := range x.Vals {
			out[i] = Permute(e, perm)
		}
		return &Record{Names: x.Names, Vals: out}
	case *Func:
		keys := make([]Value, len(x.Keys))
		vals := make([]Value, len(x.Vals))
		for i := range x.Keys {
			keys[i] = Permute(x.Keys[i], perm)
			vals[i] = Permute(x.Vals[i], perm)
		}
		return MakeFuncUnsorted(keys, vals)
	case *LazyFunc:
		return Permute(x.Force(), perm)
	}
	if IsSet(v) {
		if _, ok := v.(*Interval); ok {
			return v
		}
		if _, ok := v.(*NamedSet); ok {
			return v
		}
		es := Enumerate(v).Elems
		out := make([]Value, len(es))
		for i, e := range es {
			out[i] = Permute(e, perm)
		}
		return NewSet(out)
	}
	return v
}
