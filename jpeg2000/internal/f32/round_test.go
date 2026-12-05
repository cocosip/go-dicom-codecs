package f32

import (
	"math"
	"testing"
)

func TestLiftingOperationsRoundBeforeAddition(t *testing.T) {
	// Multiplication rounds to one value before addition. A fused multiply-add
	// keeps the extra precision and produces a non-zero result on ARM64.
	oneBelow := math.Float32frombits(0x3f7fffff)
	oneAbove := math.Float32frombits(0x3f800001)
	got := Add(-1, Mul(oneAbove, oneBelow))
	if got != 0 {
		t.Fatalf("stepwise float32 result = %08x, want zero", math.Float32bits(got))
	}
}
