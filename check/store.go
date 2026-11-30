package check

import (
	"sync/atomic"

	"github.com/taigrr/everystate-go/tla/value"
)

const chunkSize = 1 << 22

// store keeps encoded states in large pointer-free chunks. One goroutine appends; any number
// read the states already published to them.
type store struct {
	chunks [1 << 16]atomic.Pointer[[]byte]
	cur    int
	used   int
}

// add appends enc and returns its location.
func (s *store) add(enc []byte) int64 {
	c := s.chunks[s.cur].Load()
	if c == nil || s.used+len(enc) > len(*c) {
		if c != nil {
			s.cur++
		}
		size := max(chunkSize, len(enc))
		b := make([]byte, size)
		s.chunks[s.cur].Store(&b)
		s.used = 0
		c = &b
	}
	off := int64(s.cur)<<32 | int64(s.used)
	copy((*c)[s.used:], enc)
	s.used += len(enc)
	return off
}

func (s *store) get(off int64, length int32) []byte {
	c := *s.chunks[off>>32].Load()
	o := int(off & 0xffffffff)
	return c[o : o+int(length) : o+int(length)]
}

func (c *checker) load(i int32) []value.Value {
	r := &c.states[i]
	return value.DecodeState(c.store.get(r.off, r.n), len(c.s.Vars))
}

// encode returns the encoding and fingerprint of a state.
func (c *checker) encode(st []value.Value) ([]byte, uint64) {
	enc := value.EncodeState(nil, st)
	if c.s.View == nil && len(c.s.Perms) == 0 {
		return enc, value.HashBytes(enc)
	}
	return enc, c.fp(st)
}

func (c *checker) addState(enc []byte, parent, action, level int32) int32 {
	idx := int32(len(c.states))
	c.states = append(c.states, stateRec{off: c.store.add(enc), n: int32(len(enc)), parent: parent, action: action, level: level})
	return idx
}
