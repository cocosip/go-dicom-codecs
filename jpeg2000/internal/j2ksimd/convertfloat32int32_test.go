//go:build amd64 && !purego

package j2ksimd

import (
	"math"
	"testing"
)

// TestRoundFloat32ToInt32MatchesScalar pins the vector kernel to the scalar
// expression it replaces, including the tie cases where the rounding rule
// decides the result and the values above the exact float32 range. It stays
// inside the int32 domain the kernel documents: a scaled sample past 2^31 is
// out of contract, where the instruction and Go's conversion deliberately
// disagree.
func TestRoundFloat32ToInt32MatchesScalar(t *testing.T) {
	src := []float32{
		0, 1, -1, 0.5, -0.5, 1.5, -1.5, 2.5, -2.5, 3.5, -3.5,
		0.4999999, -0.4999999, 0.5000001, -0.5000001,
		1.0 / 4096, -1.0 / 4096, 0.5 / 4096, -0.5 / 4096,
		123.456, -123.456, 4095.4, 4095.5, 4095.6, -4095.5,
		1 << 30, -(1 << 30), 1<<24 + 1, -(1<<24 + 1), 2e9, -2e9,
		8388608.5, -8388608.5, 0.0000001, -0.0000001,
	}
	// Round the length up to a multiple of eight so the whole slice goes
	// through the vector path and the comparison covers every lane.
	for len(src)%8 != 0 {
		src = append(src, float32(len(src)))
	}

	for _, scale := range []float32{1, 4096, 0.5, 3} {
		dst := make([]int32, len(src))
		if n := RoundFloat32ToInt32(dst, src, scale); n != len(src) {
			t.Fatalf("scale %v: kernel wrote %d of %d samples", scale, n, len(src))
		}
		for i, v := range src {
			if math.Abs(float64(v)*float64(scale)) >= 1<<31 {
				// Out of the int32 domain the kernel documents; the scalar
				// expression wraps there and the instruction does not.
				continue
			}
			want := int32(roundScalarForTest(v, scale))
			if dst[i] != want {
				t.Fatalf("scale %v: sample %d (%v) = %d, want %d", scale, i, v, dst[i], want)
			}
		}
	}
}

// roundScalarForTest is the expression RoundFloat32ToInt32 replaces.
func roundScalarForTest(v, scale float32) int64 {
	return int64(math.RoundToEven(float64(v * scale)))
}
