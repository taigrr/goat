package value

import "encoding/binary"

// The state codec writes normalized values as compact, pointer-free bytes, so that the model
// checker can keep millions of states without loading the garbage collector. Equal values have
// equal encodings (within one run: strings are encoded by their intern id).

const (
	tFalse byte = iota
	tTrue
	tInt
	tStr
	tModel
	tSet
	tTuple
	tRecord
	tFunc
	tOp
)

// Encode appends the encoding of v to buf.
func Encode(buf []byte, v Value) []byte {
	switch x := v.(type) {
	case Bool:
		if x {
			return append(buf, tTrue)
		}
		return append(buf, tFalse)
	case Int:
		buf = append(buf, tInt)
		return binary.AppendVarint(buf, int64(x))
	case Str:
		buf = append(buf, tStr)
		return binary.AppendUvarint(buf, uint64(x))
	case Model:
		buf = append(buf, tModel)
		return binary.AppendUvarint(buf, uint64(x))
	case *Tuple:
		buf = append(buf, tTuple)
		buf = binary.AppendUvarint(buf, uint64(len(x.Elems)))
		for _, e := range x.Elems {
			buf = Encode(buf, e)
		}
		return buf
	case *Record:
		buf = append(buf, tRecord)
		buf = binary.AppendUvarint(buf, uint64(len(x.Names)))
		for i, n := range x.Names {
			buf = binary.AppendUvarint(buf, uint64(n))
			buf = Encode(buf, x.Vals[i])
		}
		return buf
	case *Func:
		buf = append(buf, tFunc)
		buf = binary.AppendUvarint(buf, uint64(len(x.Keys)))
		for i, k := range x.Keys {
			buf = Encode(buf, k)
			buf = Encode(buf, x.Vals[i])
		}
		return buf
	case *LazyFunc:
		return Encode(buf, x.Force())
	case *OpVal:
		Fail("An operator cannot be the value of a variable.")
	}
	if IsSet(v) {
		s := Enumerate(v)
		buf = append(buf, tSet)
		buf = binary.AppendUvarint(buf, uint64(len(s.Elems)))
		for _, e := range s.Elems {
			buf = Encode(buf, e)
		}
		return buf
	}
	Fail("cannot encode %s", String(v))
	return nil
}

// Decode reads one value from buf and returns it with the rest of buf.
func Decode(buf []byte) (Value, []byte) {
	t := buf[0]
	buf = buf[1:]
	switch t {
	case tFalse:
		return Bool(false), buf
	case tTrue:
		return Bool(true), buf
	case tInt:
		n, k := binary.Varint(buf)
		return Int(n), buf[k:]
	case tStr:
		n, k := binary.Uvarint(buf)
		return Str(n), buf[k:]
	case tModel:
		n, k := binary.Uvarint(buf)
		return Model(n), buf[k:]
	case tSet, tTuple:
		n, k := binary.Uvarint(buf)
		buf = buf[k:]
		es := make([]Value, n)
		for i := range es {
			es[i], buf = Decode(buf)
		}
		if t == tSet {
			return &Set{Elems: es}, buf
		}
		return &Tuple{Elems: es}, buf
	case tRecord:
		n, k := binary.Uvarint(buf)
		buf = buf[k:]
		r := &Record{Names: make([]Str, n), Vals: make([]Value, n)}
		for i := range r.Names {
			id, k := binary.Uvarint(buf)
			buf = buf[k:]
			r.Names[i] = Str(id)
			r.Vals[i], buf = Decode(buf)
		}
		return r, buf
	case tFunc:
		n, k := binary.Uvarint(buf)
		buf = buf[k:]
		f := &Func{Keys: make([]Value, n), Vals: make([]Value, n)}
		for i := range f.Keys {
			f.Keys[i], buf = Decode(buf)
			f.Vals[i], buf = Decode(buf)
		}
		return f, buf
	}
	panic("value: corrupt encoding")
}

// EncodeState encodes the values of a state.
func EncodeState(buf []byte, st []Value) []byte {
	for _, v := range st {
		buf = Encode(buf, v)
	}
	return buf
}

// DecodeState decodes n values.
func DecodeState(buf []byte, n int) []Value {
	st := make([]Value, n)
	for i := range st {
		st[i], buf = Decode(buf)
	}
	return st
}

func splitmix(x uint64) uint64 {
	x ^= x >> 30
	x *= 0xbf58476d1ce4e5b9
	x ^= x >> 27
	x *= 0x94d049bb133111eb
	x ^= x >> 31
	return x
}

// HashBytes is a fast 64-bit hash of an encoding (used as the state fingerprint).
func HashBytes(b []byte) uint64 {
	h := uint64(0x9e3779b97f4a7c15) ^ uint64(len(b))
	for len(b) >= 8 {
		h = splitmix(h ^ binary.LittleEndian.Uint64(b))
		b = b[8:]
	}
	var w uint64
	for i := len(b) - 1; i >= 0; i-- {
		w = w<<8 | uint64(b[i])
	}
	return splitmix(h ^ w ^ uint64(len(b))<<59)
}
