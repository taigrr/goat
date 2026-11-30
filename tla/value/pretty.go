package value

import "strings"

// Pretty prints v as TLC prints values in traces: flat when it fits in width columns,
// otherwise broken over lines with each element of a set, sequence, record or function on
// its own line.
func Pretty(v Value, width int) string {
	var sb strings.Builder
	pretty(&sb, v, 0, width, 0)
	return sb.String()
}

func breakable(v Value) bool {
	switch x := v.(type) {
	case *Set:
		return len(x.Elems) > 0
	case *Tuple:
		return len(x.Elems) > 0
	case *Record:
		return len(x.Names) > 0
	case *Func:
		return len(x.Keys) > 0
	case *LazyFunc:
		return breakable(x.Force())
	case *LazySet, *UnionSet:
		return breakable(Enumerate(v))
	}
	return false
}

func spaces(sb *strings.Builder, n int) {
	for i := 0; i < n; i++ {
		sb.WriteByte(' ')
	}
}

// pretty writes v starting at column col.
func pretty(sb *strings.Builder, v Value, col, width, trail int) {
	flat := String(v)
	if col+len(flat)+trail <= width || !breakable(v) {
		sb.WriteString(flat)
		return
	}
	switch x := v.(type) {
	case *LazyFunc:
		pretty(sb, x.Force(), col, width, trail)
	case *LazySet:
		pretty(sb, x.Force(), col, width, trail)
	case *UnionSet:
		pretty(sb, Enumerate(x), col, width, trail)
	case *Set:
		list(sb, "{ ", " }", x.Elems, col, width, trail)
	case *Tuple:
		list(sb, "<< ", " >>", x.Elems, col, width, trail)
	case *Record:
		sb.WriteString("[ ")
		in := col + 2
		for i, n := range x.Names {
			if i > 0 {
				sb.WriteString(",\n")
				spaces(sb, in)
			}
			t := 1
			if i == len(x.Names)-1 {
				t = 2 + trail
			}
			mapping(sb, n.Text(), " |-> ", x.Vals[i], in, width, t)
		}
		sb.WriteString(" ]")
	case *Func:
		sb.WriteString("( ")
		in := col + 2
		for i, k := range x.Keys {
			if i > 0 {
				sb.WriteString(" @@\n")
				spaces(sb, in)
			}
			ks := String(k)
			t := 3
			if i == len(x.Keys)-1 {
				t = 2 + trail
			}
			mapping(sb, ks, " :> ", x.Vals[i], in, width, t)
		}
		sb.WriteString(" )")
	default:
		sb.WriteString(flat)
	}
}

func list(sb *strings.Builder, open, close string, elems []Value, col, width, trail int) {
	sb.WriteString(open)
	in := col + len(open)
	for i, e := range elems {
		if i > 0 {
			sb.WriteString(",\n")
			spaces(sb, in)
		}
		t := 1
		if i == len(elems)-1 {
			t = len(close) + trail
		}
		pretty(sb, e, in, width, t)
	}
	sb.WriteString(close)
}

// mapping writes "key sep value" at column col, moving a value that does not fit onto the
// next line, indented four columns past the key.
func mapping(sb *strings.Builder, key, sep string, val Value, col, width, trail int) {
	sb.WriteString(key)
	vcol := col + len(key) + len(sep)
	flat := String(val)
	if vcol+len(flat)+trail <= width || !breakable(val) {
		sb.WriteString(sep)
		sb.WriteString(flat)
		return
	}
	sb.WriteString(strings.TrimRight(sep, " "))
	sb.WriteString("\n")
	spaces(sb, col+4)
	pretty(sb, val, col+4, width, trail)
}
