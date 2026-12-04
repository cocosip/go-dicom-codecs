//go:build !arm64

package wavelet

// The other backends do not contract a multiply and an add into a fused
// multiply-add, so the lifting steps round exactly as OpenJPH's scalar C does
// and the bit round-trip the ARM64 build needs would only cost register moves.
func float32Add(a, b float32) float32 { return a + b }

func float32Sub(a, b float32) float32 { return a - b }

func float32Mul(a, b float32) float32 { return a * b }
