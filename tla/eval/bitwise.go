package eval

import (
	"math/bits"

	"github.com/taigrr/goat/tla/value"
)

// Native Bitwise operators. They compute what the module's recursive definitions compute:
// bits below the bit length of the larger argument, with the smaller one in two's complement.
// The definitions do not terminate when the larger argument (or Not's argument, or shiftR's
// position) is negative; these fail instead.

func bitMask(n int64) int64 {
	return int64(uint64(1)<<bits.Len64(uint64(n)) - 1)
}

func bitwise2(name string, op func(a, b int64) int64) builtin {
	return fn2(func(_ *Ctx, x, y value.Value) value.Value {
		a, b := argInt(x, 0, name), argInt(y, 1, name)
		if a < b {
			a, b = b, a
		}
		if a < 0 {
			value.Fail("%s is defined for non-negative integers, but was applied to %d and %d", name, argInt(x, 0, name), argInt(y, 1, name))
		}
		return value.Int(op(a, b) & bitMask(a))
	})
}

func init() {
	override("Bitwise", "&", bitwise2("&", func(a, b int64) int64 { return a & b }))
	override("Bitwise", "|", bitwise2("|", func(a, b int64) int64 { return a | b }))
	override("Bitwise", "^^", bitwise2("^^", func(a, b int64) int64 { return a ^ b }))
	override("Bitwise", "Not", fn1(func(_ *Ctx, x value.Value) value.Value {
		a := argInt(x, 0, "Not")
		if a < 0 {
			value.Fail("Not is defined for non-negative integers, but was applied to %d", a)
		}
		return value.Int(^a & bitMask(a))
	}))
	override("Bitwise", "shiftR", fn2(func(_ *Ctx, x, y value.Value) value.Value {
		n, pos := argInt(x, 0, "shiftR"), argInt(y, 1, "shiftR")
		if pos < 0 {
			value.Fail("shiftR is defined for non-negative positions, but was applied to %d", pos)
		}
		if pos >= 63 {
			if n < 0 {
				return value.Int(-1)
			}
			return value.Int(0)
		}
		return value.Int(n >> pos)
	}))
}
