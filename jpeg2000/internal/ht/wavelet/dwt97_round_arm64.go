//go:build arm64

package wavelet

import "math"

// These helpers make each float32 operation observable before the next one.
// Without the explicit bit round-trip the ARM64 backend may fuse the lifting
// multiply/add sequence into FMA and produce different OpenJPH code-blocks.
func float32Add(a, b float32) float32 {
	return math.Float32frombits(math.Float32bits(a + b))
}

func float32Sub(a, b float32) float32 {
	return math.Float32frombits(math.Float32bits(a - b))
}

func float32Mul(a, b float32) float32 {
	return math.Float32frombits(math.Float32bits(a * b))
}
