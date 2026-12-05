//go:build arm64

package f32

import "math"

// These helpers make each float32 operation observable before the next one.
// Without the explicit bit round-trip the ARM64 backend may fuse the lifting
// multiply/add sequence into FMA and produce different code-blocks.

// Add returns a + b with the float32 result made observable.
func Add(a, b float32) float32 {
	return math.Float32frombits(math.Float32bits(a + b))
}

// Sub returns a - b with the float32 result made observable.
func Sub(a, b float32) float32 {
	return math.Float32frombits(math.Float32bits(a - b))
}

// Mul returns a * b with the float32 result made observable.
func Mul(a, b float32) float32 {
	return math.Float32frombits(math.Float32bits(a * b))
}
