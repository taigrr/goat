package eval

import "testing"

func floorMod(a, b int64) int64 { return a - b*floorDiv(a, b) }

// refBitwise follows Bitwise.tla's recursive definition of &, | and ^^.
func refBitwise(x, y int64, bit func(xb, yb int64) int64) int64 {
	if x < y {
		x, y = y, x
	}
	var r int64
	exp := int64(1)
	for m := x; m != 0; m = floorDiv(m, 2) {
		r += exp * bit(floorMod(floorDiv(x, exp), 2), floorMod(floorDiv(y, exp), 2))
		exp *= 2
	}
	return r
}

func TestBitwiseMatchesDefinition(t *testing.T) {
	ops := []struct {
		name   string
		native func(a, b int64) int64
		bit    func(xb, yb int64) int64
	}{
		{"&", func(a, b int64) int64 { return a & b }, func(x, y int64) int64 { return x * y }},
		{"|", func(a, b int64) int64 { return a | b }, func(x, y int64) int64 { return (x + y + x*y) % 2 }},
		{"^^", func(a, b int64) int64 { return a ^ b }, func(x, y int64) int64 { return (x + y) % 2 }},
	}
	for _, op := range ops {
		for x := int64(0); x < 70; x++ {
			for y := int64(-70); y < 70; y++ {
				a, b := x, y
				if a < b {
					a, b = b, a
				}
				got := op.native(a, b) & bitMask(a)
				if want := refBitwise(x, y, op.bit); got != want {
					t.Fatalf("%d %s %d = %d, want %d", x, op.name, y, got, want)
				}
			}
		}
	}
}
