//go:build !arm64

package f32

// The non-ARM64 backends do not contract a multiply and an add into a fused
// multiply-add, so the lifting steps round exactly as the scalar C references
// do and the bit round-trip the ARM64 build needs would only cost register
// moves.

// Add returns a + b rounded to float32.
func Add(a, b float32) float32 { return a + b }

// Sub returns a - b rounded to float32.
func Sub(a, b float32) float32 { return a - b }

// Mul returns a * b rounded to float32.
func Mul(a, b float32) float32 { return a * b }
