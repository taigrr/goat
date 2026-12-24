package value

import (
	"math/bits"
	"slices"
	"sort"
)

// --- construction helpers ---

// NewSet builds a normalized set from arbitrary elements.
func NewSet(elems []Value) *Set {
	if len(elems) <= 1 {
		return &Set{Elems: elems}
	}
	sorted := true
	for i := 1; i < len(elems); i++ {
		if Compare(elems[i-1], elems[i]) >= 0 {
			sorted = false
			break
		}
	}
	if sorted {
		return &Set{Elems: elems}
	}
	slices.SortStableFunc(elems, Compare)
	out := elems[:1]
	for _, e := range elems[1:] {
		if Compare(out[len(out)-1], e) != 0 {
			out = append(out, e)
		}
	}
	return &Set{Elems: out}
}

// EmptySet is {}.
var EmptySet = &Set{}

// MakeFunc builds a function from sorted distinct keys, normalizing it to a Tuple or Record.
func MakeFunc(keys, vals []Value) Value {
	if len(keys) == 0 {
		return &Tuple{}
	}
	isSeq, isRec := true, true
	for i, k := range keys {
		if n, ok := k.(Int); !ok || int(n) != i+1 {
			isSeq = false
		}
		if _, ok := k.(Str); !ok {
			isRec = false
		}
	}
	if isSeq {
		return &Tuple{Elems: vals}
	}
	if isRec {
		names := make([]Str, len(keys))
		for i, k := range keys {
			names[i] = k.(Str)
		}
		return &Record{Names: names, Vals: vals}
	}
	return &Func{Keys: keys, Vals: vals}
}

// MakeFuncUnsorted builds a function from keys in any order (keys distinct).
func MakeFuncUnsorted(keys, vals []Value) Value {
	idx := make([]int, len(keys))
	for i := range idx {
		idx[i] = i
	}
	slices.SortStableFunc(idx, func(a, b int) int { return Compare(keys[a], keys[b]) })
	k2 := make([]Value, len(keys))
	v2 := make([]Value, len(keys))
	for i, j := range idx {
		k2[i], v2[i] = keys[j], vals[j]
	}
	return MakeFunc(k2, v2)
}

// MakeRecord builds a record from field names in any order.
func MakeRecord(names []Str, vals []Value) *Record {
	idx := make([]int, len(names))
	for i := range idx {
		idx[i] = i
	}
	sort.SliceStable(idx, func(a, b int) bool { return names[idx[a]] < names[idx[b]] })
	r := &Record{Names: make([]Str, len(names)), Vals: make([]Value, len(names))}
	for i, j := range idx {
		r.Names[i], r.Vals[i] = names[j], vals[j]
	}
	return r
}

// FcnParts returns a function's domain keys and values.
func FcnParts(v Value) (keys, vals []Value) {
	switch f := v.(type) {
	case *Tuple:
		keys = make([]Value, len(f.Elems))
		for i := range f.Elems {
			keys[i] = Int(i + 1)
		}
		return keys, f.Elems
	case *Record:
		keys = make([]Value, len(f.Names))
		for i, n := range f.Names {
			keys[i] = n
		}
		return keys, f.Vals
	case *Func:
		return f.Keys, f.Vals
	case *LazyFunc:
		return FcnParts(f.Force())
	}
	Fail("Attempted to apply a non-function %s", String(v))
	return nil, nil
}

// FcnLen is the size of a function's domain.
func FcnLen(v Value) int {
	switch f := v.(type) {
	case *Tuple:
		return len(f.Elems)
	case *Record:
		return len(f.Names)
	case *Func:
		return len(f.Keys)
	case *LazyFunc:
		return FcnLen(f.Force())
	}
	return 0
}

// Apply returns f[x], reporting ok=false if x is not in the domain.
// LookupStrict finds x among a function's sorted keys as TLC does (binary search with an
// inclusive upper bound), failing when x cannot be compared with a key.
func LookupStrict(keys []Value, x Value) (int, bool) {
	lo, hi := 0, len(keys)-1
	for lo <= hi {
		m := (lo + hi) / 2
		switch c := Compare(keys[m], x); {
		case c == 0:
			return m, true
		case c < 0:
			lo = m + 1
		default:
			hi = m - 1
		}
	}
	return -1, false
}

func Apply(f Value, x Value) (Value, bool) {
	switch fv := f.(type) {
	case *LazyFunc:
		return fv.Apply(x)
	case *Tuple:
		n, ok := x.(Int)
		if !ok || n < 1 || int(n) > len(fv.Elems) {
			return nil, false
		}
		return fv.Elems[n-1], true
	case *Record:
		s, ok := x.(Str)
		if !ok {
			return nil, false
		}
		for i, n := range fv.Names {
			if n == s {
				return fv.Vals[i], true
			}
		}
		return nil, false
	case *Func:
		lo, hi := 0, len(fv.Keys)
		for lo < hi {
			m := (lo + hi) / 2
			c, ok := tryCompare(fv.Keys[m], x)
			if !ok {
				for i, k := range fv.Keys {
					if eq, ok := tryEqual(k, x); ok && eq {
						return fv.Vals[i], true
					}
				}
				return nil, false
			}
			switch {
			case c == 0:
				return fv.Vals[m], true
			case c < 0:
				lo = m + 1
			default:
				hi = m
			}
		}
		return nil, false
	}
	Fail("A non-function (%s) was applied as a function.", String(f))
	return nil, false
}

// --- order ---

func kindClass(v Value) int {
	switch v.Kind() {
	case KBool:
		return 1
	case KInt:
		return 2
	case KStr:
		return 3
	case KModel:
		return 0
	case KTuple, KRecord, KFunc:
		return 5
	case KOpVal:
		return 6
	}
	return 4 // sets
}

func compareFail(a, b Value) {
	Fail("Attempted to compare the %s with the %s", TypeName(a), TypeName(b))
}

// tryCompare compares without raising errors for incomparable kinds.
func tryCompare(a, b Value) (c int, ok bool) {
	defer func() {
		if r := recover(); r != nil {
			if _, isErr := r.(*Error); !isErr {
				panic(r)
			}
			ok = false
		}
	}()
	return Compare(a, b), true
}

func tryEqual(a, b Value) (eq bool, ok bool) {
	defer func() {
		if r := recover(); r != nil {
			if _, isErr := r.(*Error); !isErr {
				panic(r)
			}
			ok = false
		}
	}()
	return Equal(a, b), true
}

func cmpInt(a, b int64) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

// Compare orders values as TLC normalizes sets: model values first, then by kind; numbers
// numerically, strings by interning order, sets by size then elements, functions by domain
// size, then domain, then range.
func Compare(a, b Value) int {
	ca, cb := kindClass(a), kindClass(b)
	if ca == 0 || cb == 0 {
		if ca == 0 && cb == 0 {
			return cmpInt(int64(a.(Model)), int64(b.(Model)))
		}
		if ca == 0 {
			return -1
		}
		return 1
	}
	if ca != cb {
		compareFail(a, b)
	}
	switch ca {
	case 1:
		x, y := a.(Bool), b.(Bool)
		switch {
		case x == y:
			return 0
		case !bool(x):
			return -1
		}
		return 1
	case 2:
		return cmpInt(int64(a.(Int)), int64(b.(Int)))
	case 3:
		return cmpInt(int64(a.(Str)), int64(b.(Str)))
	case 4:
		if ia, ok := a.(*Interval); ok {
			if ib, ok := b.(*Interval); ok {
				na, nb := intervalSize(ia), intervalSize(ib)
				if na != nb {
					return cmpInt(na, nb)
				}
				if na == 0 {
					return 0
				}
				return cmpInt(ia.Lo, ib.Lo)
			}
		}
		sa, sb := Enumerate(a), Enumerate(b)
		if len(sa.Elems) != len(sb.Elems) {
			return cmpInt(int64(len(sa.Elems)), int64(len(sb.Elems)))
		}
		for i := range sa.Elems {
			if c := Compare(sa.Elems[i], sb.Elems[i]); c != 0 {
				return c
			}
		}
		return 0
	case 5:
		if ta, ok := a.(*Tuple); ok {
			if tb, ok := b.(*Tuple); ok {
				if len(ta.Elems) != len(tb.Elems) {
					return cmpInt(int64(len(ta.Elems)), int64(len(tb.Elems)))
				}
				for i := range ta.Elems {
					if c := Compare(ta.Elems[i], tb.Elems[i]); c != 0 {
						return c
					}
				}
				return 0
			}
		}
		if ra, ok := a.(*Record); ok {
			if rb, ok := b.(*Record); ok {
				if len(ra.Names) != len(rb.Names) {
					return cmpInt(int64(len(ra.Names)), int64(len(rb.Names)))
				}
				for i := range ra.Names {
					if c := cmpInt(int64(ra.Names[i]), int64(rb.Names[i])); c != 0 {
						return c
					}
				}
				for i := range ra.Vals {
					if c := Compare(ra.Vals[i], rb.Vals[i]); c != 0 {
						return c
					}
				}
				return 0
			}
		}
		ka, va := FcnParts(a)
		kb, vb := FcnParts(b)
		if len(ka) != len(kb) {
			return cmpInt(int64(len(ka)), int64(len(kb)))
		}
		for i := range ka {
			if c := Compare(ka[i], kb[i]); c != 0 {
				return c
			}
		}
		for i := range va {
			if c := Compare(va[i], vb[i]); c != 0 {
				return c
			}
		}
		return 0
	}
	compareFail(a, b)
	return 0
}

func intervalSize(i *Interval) int64 {
	if i.Hi < i.Lo {
		return 0
	}
	return i.Hi - i.Lo + 1
}

// Equal is TLA+ equality. Comparing values of different kinds is an error, except that a
// model value is unequal to every other value.
func Equal(a, b Value) bool {
	ca, cb := kindClass(a), kindClass(b)
	if ca == 0 || cb == 0 {
		if ca == 0 && cb == 0 {
			return a.(Model) == b.(Model)
		}
		return false
	}
	if ca != cb {
		Fail("Attempted to check equality of the %s with the %s", TypeName(a), TypeName(b))
	}
	switch ca {
	case 1:
		return a.(Bool) == b.(Bool)
	case 2:
		return a.(Int) == b.(Int)
	case 3:
		return a.(Str) == b.(Str)
	case 4:
		if ia, ok := a.(*Interval); ok {
			if ib, ok := b.(*Interval); ok {
				na, nb := intervalSize(ia), intervalSize(ib)
				return na == nb && (na == 0 || ia.Lo == ib.Lo)
			}
		}
		if isInfinite(a) || isInfinite(b) {
			na, oka := a.(*NamedSet)
			nb, okb := b.(*NamedSet)
			if oka && okb {
				return na.Name == nb.Name
			}
			if isInfinite(a) != isInfinite(b) {
				return false
			}
		}
		sa, sb := Enumerate(a), Enumerate(b)
		if len(sa.Elems) != len(sb.Elems) {
			return false
		}
		for i := range sa.Elems {
			if !Equal(sa.Elems[i], sb.Elems[i]) {
				return false
			}
		}
		return true
	case 5:
		if !explicitFcn(a) || !explicitFcn(b) {
			return Compare(a, b) == 0
		}
		ka, va := FcnParts(a)
		kb, vb := FcnParts(b)
		if len(ka) != len(kb) {
			return false
		}
		for i := range ka {
			if c, ok := tryCompare(ka[i], kb[i]); !ok || c != 0 {
				return false
			}
		}
		for i := range va {
			if !Equal(va[i], vb[i]) {
				return false
			}
		}
		return true
	}
	return a == b
}


func isInfinite(v Value) bool {
	switch x := v.(type) {
	case *NamedSet, *SeqSet:
		return true
	case *Subset:
		return isInfinite(x.Base)
	}
	return false
}

// --- enumeration ---

// Enumerate returns v as an explicit set.
func Enumerate(v Value) *Set {
	switch s := v.(type) {
	case *FuncSet:
		if s.Bad != nil {
			panic(s.Bad)
		}
	case *RecordSet:
		if s.Bad != nil {
			panic(s.Bad)
		}
	}
	switch s := v.(type) {
	case *Set:
		return s
	case *Interval:
		n := intervalSize(s)
		out := make([]Value, 0, n)
		for i := s.Lo; i <= s.Hi; i++ {
			out = append(out, Int(i))
		}
		return &Set{Elems: out}
	case *Subset:
		base := Enumerate(s.Base).Elems
		if len(base) > 30 {
			Fail("Attempted to enumerate SUBSET of a set with %d elements.", len(base))
		}
		n := 1 << len(base)
		out := make([]Value, 0, n)
		// by size, then lexicographic: the order TLC's normalization gives
		var rec func(start int, cur []Value, k int)
		for k := 0; k <= len(base); k++ {
			rec = func(start int, cur []Value, k int) {
				if len(cur) == k {
					out = append(out, &Set{Elems: append([]Value(nil), cur...)})
					return
				}
				for i := start; i <= len(base)-(k-len(cur)); i++ {
					rec(i+1, append(cur, base[i]), k)
				}
			}
			rec(0, nil, k)
		}
		return &Set{Elems: out}
	case *Product:
		comps := make([][]Value, len(s.Sets))
		total := 1
		for i, c := range s.Sets {
			comps[i] = Enumerate(c).Elems
			total *= len(comps[i])
		}
		out := make([]Value, 0, total)
		idx := make([]int, len(comps))
		if total == 0 {
			return EmptySet
		}
		for {
			t := make([]Value, len(comps))
			for i := range comps {
				t[i] = comps[i][idx[i]]
			}
			out = append(out, &Tuple{Elems: t})
			k := len(idx) - 1
			for k >= 0 {
				idx[k]++
				if idx[k] < len(comps[k]) {
					break
				}
				idx[k] = 0
				k--
			}
			if k < 0 {
				break
			}
		}
		return &Set{Elems: out}
	case *FuncSet:
		dom := Enumerate(s.Dom).Elems
		rng := Enumerate(s.Rng).Elems
		if len(dom) == 0 {
			return &Set{Elems: []Value{&Tuple{}}}
		}
		if len(rng) == 0 {
			return EmptySet
		}
		var out []Value
		idx := make([]int, len(dom))
		for {
			vals := make([]Value, len(dom))
			for i := range dom {
				vals[i] = rng[idx[i]]
			}
			out = append(out, MakeFunc(dom, vals))
			k := len(idx) - 1
			for k >= 0 {
				idx[k]++
				if idx[k] < len(rng) {
					break
				}
				idx[k] = 0
				k--
			}
			if k < 0 {
				break
			}
		}
		return NewSet(out)
	case *RecordSet:
		comps := make([][]Value, len(s.Sets))
		for i, c := range s.Sets {
			comps[i] = Enumerate(c).Elems
			if len(comps[i]) == 0 {
				return EmptySet
			}
		}
		var out []Value
		idx := make([]int, len(comps))
		for {
			vals := make([]Value, len(comps))
			for i := range comps {
				vals[i] = comps[i][idx[i]]
			}
			out = append(out, &Record{Names: s.Names, Vals: vals})
			k := len(idx) - 1
			for k >= 0 {
				idx[k]++
				if idx[k] < len(comps[k]) {
					break
				}
				idx[k] = 0
				k--
			}
			if k < 0 {
				break
			}
		}
		return NewSet(out)
	case *LazySet:
		return s.Force()
	case *UnionSet:
		var all []Value
		for _, x := range s.Sets {
			all = append(all, Enumerate(x).Elems...)
		}
		return NewSet(all)
	case *NamedSet:
		Fail("Attempted to enumerate %s.", s.Name)
	case *SeqSet:
		Fail("Attempted to enumerate Seq(%s).", String(s.Base))
	}
	Fail("Attempted to enumerate a non-set value %s.", String(v))
	return nil
}

// Cardinality returns the number of elements of a finite set.
func Cardinality(v Value) int64 {
	if isInfinite(v) {
		Fail("Attempted to compute the cardinality of the infinite set %s", String(v))
	}
	switch s := v.(type) {
	case *Interval:
		return intervalSize(s)
	case *Set:
		return int64(len(s.Elems))
	case *Subset:
		n := Cardinality(s.Base)
		return 1 << n
	case *Product:
		t := int64(1)
		for _, c := range s.Sets {
			t *= Cardinality(c)
		}
		return t
	}
	return int64(len(Enumerate(v).Elems))
}

// Member reports whether x \in s.
func Member(x, s Value) bool {
	switch set := s.(type) {
	case *Set:
		es := set.Elems
		if len(es) == 0 {
			return false
		}
		_, found := LookupStrict(es, x)
		return found
	case *Interval:
		n, ok := x.(Int)
		if !ok {
			if x.Kind() == KModel || set.Lo > set.Hi {
				return false
			}
			Fail("Attempted to check if the value:\n%s\nis in the integer interval %s", String(x), String(set))
		}
		return int64(n) >= set.Lo && int64(n) <= set.Hi
	case *NamedSet:
		var ok bool
		switch set.Name {
		case "Nat":
			var n Int
			n, ok = x.(Int)
			if ok {
				return n >= 0
			}
		case "Int", "Real":
			_, ok = x.(Int)
		case "STRING":
			_, ok = x.(Str)
		}
		if !ok && x.Kind() != KModel {
			Fail("Attempted to check if the value:\n%s\nis in %s.", String(x), set.Name)
		}
		return ok
	case *Subset:
		if !IsSet(x) {
			return false
		}
		for _, e := range Enumerate(x).Elems {
			if !Member(e, set.Base) {
				return false
			}
		}
		return true
	case *Product:
		t, ok := x.(*Tuple)
		if !ok || len(t.Elems) != len(set.Sets) {
			return false
		}
		for i, e := range t.Elems {
			if !Member(e, set.Sets[i]) {
				return false
			}
		}
		return true
	case *FuncSet:
		if !IsFcn(x) {
			return false
		}
		keys, vals := FcnParts(x)
		dom := Enumerate(set.Dom)
		if len(dom.Elems) != len(keys) {
			return false
		}
		for i, k := range keys {
			if !Equal(k, dom.Elems[i]) {
				return false
			}
			if !Member(vals[i], set.Rng) {
				return false
			}
		}
		return true
	case *RecordSet:
		r, ok := x.(*Record)
		if !ok || len(r.Names) != len(set.Names) {
			return false
		}
		for i, n := range r.Names {
			if n != set.Names[i] || !Member(r.Vals[i], set.Sets[i]) {
				return false
			}
		}
		return true
	case *SeqSet:
		t, ok := x.(*Tuple)
		if !ok {
			if f, ok := x.(*Func); ok && len(f.Keys) == 0 {
				return true
			}
			return false
		}
		for _, e := range t.Elems {
			if !Member(e, set.Base) {
				return false
			}
		}
		return true
	case *LazySet:
		if set.Member != nil && set.set == nil {
			return set.Member(x)
		}
		return Member(x, set.Force())
	case *UnionSet:
		for _, u := range set.Sets {
			if Member(x, u) {
				return true
			}
		}
		return false
	}
	Fail("Attempted to check if the value:\n%s\nis an element of the non-set %s.", String(x), String(s))
	return false
}

// --- fingerprints ---

const (
	fpSeed = 0x9e3779b97f4a7c15
	fpMul  = 0xff51afd7ed558ccd
)

func mix(h, x uint64) uint64 {
	h ^= x
	h *= fpMul
	h ^= h >> 33
	return bits.RotateLeft64(h, 27)*5 + 0x52dce729
}

func mixString(h uint64, s string) uint64 {
	h = mix(h, uint64(len(s)))
	for len(s) >= 8 {
		var w uint64
		for i := 0; i < 8; i++ {
			w |= uint64(s[i]) << (8 * i)
		}
		h = mix(h, w)
		s = s[8:]
	}
	var w uint64
	for i := 0; i < len(s); i++ {
		w |= uint64(s[i]) << (8 * i)
	}
	return mix(h, w)
}

// Fingerprint hashes a value so that equal values have equal fingerprints.
func Fingerprint(h uint64, v Value) uint64 {
	switch x := v.(type) {
	case Bool:
		if x {
			return mix(h, 0x11)
		}
		return mix(h, 0x10)
	case Int:
		return mix(mix(h, 0x20), uint64(x))
	case Str:
		return mixString(mix(h, 0x30), x.Text())
	case Model:
		return mixString(mix(h, 0x40), x.Name())
	case *Tuple:
		h = mix(mix(h, 0x60), uint64(len(x.Elems)))
		for i, e := range x.Elems {
			h = Fingerprint(mix(h, uint64(i+1)), e)
		}
		return h
	case *Record:
		h = mix(mix(h, 0x60), uint64(len(x.Names)))
		for i, n := range x.Names {
			h = mixString(mix(h, 0x30), n.Text())
			h = Fingerprint(h, x.Vals[i])
		}
		return h
	case *Func:
		h = mix(mix(h, 0x60), uint64(len(x.Keys)))
		for i, k := range x.Keys {
			if n, ok := k.(Int); ok {
				h = mix(h, uint64(n))
			} else {
				h = Fingerprint(h, k)
			}
			h = Fingerprint(h, x.Vals[i])
		}
		return h
	case *OpVal:
		return mixString(mix(h, 0x70), x.Name)
	case *LazyFunc:
		return Fingerprint(h, x.Force())
	}
	if IsSet(v) {
		s := Enumerate(v)
		h = mix(mix(h, 0x50), uint64(len(s.Elems)))
		for _, e := range s.Elems {
			h = Fingerprint(h, e)
		}
		return h
	}
	return h
}

// FP is the fingerprint of a single value.
func FP(v Value) uint64 { return Fingerprint(fpSeed, v) }

// Seed is the initial fingerprint state.
const Seed uint64 = fpSeed

// UnionSorted merges two normalized sets.
func UnionSorted(a, b *Set) *Set {
	if len(a.Elems) == 0 {
		return b
	}
	if len(b.Elems) == 0 {
		return a
	}
	out := make([]Value, 0, len(a.Elems)+len(b.Elems))
	i, j := 0, 0
	for i < len(a.Elems) && j < len(b.Elems) {
		switch c := Compare(a.Elems[i], b.Elems[j]); {
		case c < 0:
			out = append(out, a.Elems[i])
			i++
		case c > 0:
			out = append(out, b.Elems[j])
			j++
		default:
			out = append(out, a.Elems[i])
			i++
			j++
		}
	}
	out = append(out, a.Elems[i:]...)
	out = append(out, b.Elems[j:]...)
	return &Set{Elems: out}
}

// KindClass is the ordering class of a value (0 for model values).
func KindClass(v Value) int { return kindClass(v) }

// DiffSorted is a \ b for normalized sets of one kind.
func DiffSorted(a, b *Set) *Set {
	if len(b.Elems) == 0 || len(a.Elems) == 0 {
		return a
	}
	out := make([]Value, 0, len(a.Elems))
	j := 0
	for _, e := range a.Elems {
		for j < len(b.Elems) && Compare(b.Elems[j], e) < 0 {
			j++
		}
		if j < len(b.Elems) && Compare(b.Elems[j], e) == 0 {
			continue
		}
		out = append(out, e)
	}
	if len(out) == len(a.Elems) {
		return a
	}
	return &Set{Elems: out}
}

// Insert returns s \cup {e} for a normalized set of e's kind.
func Insert(s *Set, e Value) *Set {
	i := sort.Search(len(s.Elems), func(i int) bool { return Compare(s.Elems[i], e) >= 0 })
	if i < len(s.Elems) && Compare(s.Elems[i], e) == 0 {
		return s
	}
	out := make([]Value, len(s.Elems)+1)
	copy(out, s.Elems[:i])
	out[i] = e
	copy(out[i+1:], s.Elems[i:])
	return &Set{Elems: out}
}

// Remove returns s \ {e} for a normalized set of e's kind.
func Remove(s *Set, e Value) *Set {
	i := sort.Search(len(s.Elems), func(i int) bool { return Compare(s.Elems[i], e) >= 0 })
	if i == len(s.Elems) || Compare(s.Elems[i], e) != 0 {
		return s
	}
	out := make([]Value, len(s.Elems)-1)
	copy(out, s.Elems[:i])
	copy(out[i:], s.Elems[i+1:])
	return &Set{Elems: out}
}

func explicitFcn(v Value) bool {
	switch v.(type) {
	case *Tuple, *Record, *Func:
		return true
	}
	return false
}
