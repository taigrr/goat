package check

import (
	"sync/atomic"

	"github.com/taigrr/everystate-go/tla/value"
)

const chunkSize = 1 << 22

// store keeps encoded states in large pointer-free chunks. Writers fill chunks of their own;
// readers can read any state already published to them.
type store struct {
	chunks    [1 << 16]atomic.Pointer[[]byte]
	nextChunk atomic.Int64
	main      storeWriter
}

type storeWriter struct {
	chunk int64
	buf   []byte
	used  int
}

func (s *store) add(enc []byte) int64 { return s.addW(&s.main, enc) }

// addW appends enc with writer w and returns its location.
func (s *store) addW(w *storeWriter, enc []byte) int64 {
	if w.buf == nil || w.used+len(enc) > len(w.buf) {
		size := max(chunkSize, len(enc))
		w.buf = make([]byte, size)
		w.chunk = s.nextChunk.Add(1) - 1
		w.used = 0
		b := w.buf
		s.chunks[w.chunk].Store(&b)
	}
	off := w.chunk<<32 | int64(w.used)
	copy(w.buf[w.used:], enc)
	w.used += len(enc)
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
	c.scratch = value.EncodeState(c.scratch[:0], st)
	enc := c.scratch
	if c.s.View == nil && len(c.s.Perms) == 0 {
		return enc, value.HashBytes(enc)
	}
	return enc, c.fp(st)
}

// addState stores a state (enc may be the scratch buffer; it is copied).
func (c *checker) addState(enc []byte, parent, action, level int32) int32 {
	idx := int32(len(c.states))
	c.states = append(c.states, stateRec{off: c.store.add(enc), n: int32(len(enc)), parent: parent, action: action, level: level})
	return idx
}
