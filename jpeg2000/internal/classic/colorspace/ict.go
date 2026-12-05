// Package colorspace provides color transform utilities for JPEG 2000.
package colorspace

import "math"

// Inverse ICT coefficients exactly as OpenJPEG's opj_mct_decode_real spells
// them: float32 literals 1.402f, 0.34413f, 0.71414f and 1.772f.
const (
	ictRCr float32 = 1.402
	ictGCb float32 = 0.34413
	ictGCr float32 = 0.71414
	ictBCb float32 = 1.772
)

// ICTInverseFloat32 matches OpenJPEG's opj_mct_decode_real operation order:
//   r = y + (cr * 1.402f)
//   g = y - (cb * 0.34413f) - (cr * 0.71414f)
//   b = y + (cb * 1.772f)
// The bit round-trip helpers stop the compiler from fusing a multiply and an
// add, because OpenJPEG rounds every float32 operation separately.
func ICTInverseFloat32(y, cb, cr float32) (r, g, b float32) {
	r = float32Add(y, float32Mul(cr, ictRCr))
	g = float32Sub(float32Sub(y, float32Mul(cb, ictGCb)), float32Mul(cr, ictGCr))
	b = float32Add(y, float32Mul(cb, ictBCb))
	return
}

// ApplyInverseICTToFloatComponents converts YCbCr components to RGB in place,
// keeping OpenJPEG's float32 domain so samples are rounded exactly once.
func ApplyInverseICTToFloatComponents(y, cb, cr []float32) {
	n := min(len(y), min(len(cb), len(cr)))
	for i := 0; i < n; i++ {
		y[i], cb[i], cr[i] = ICTInverseFloat32(y[i], cb[i], cr[i])
	}
}

func float32Add(a, b float32) float32 {
	return math.Float32frombits(math.Float32bits(a + b))
}

func float32Sub(a, b float32) float32 {
	return math.Float32frombits(math.Float32bits(a - b))
}

func float32Mul(a, b float32) float32 {
	return math.Float32frombits(math.Float32bits(a * b))
}

// ICTForward applies the irreversible color transform (JPEG 2000 ICT).
// This matches OpenJPEG: no 128 offset; input is already level-shifted.
func ICTForward(r, g, b int32) (y, cb, cr int32) {
	y = int32(math.Round(0.299*float64(r) + 0.587*float64(g) + 0.114*float64(b)))
	cb = int32(math.Round(-0.16875*float64(r) - 0.331260*float64(g) + 0.5*float64(b)))
	cr = int32(math.Round(0.5*float64(r) - 0.41869*float64(g) - 0.08131*float64(b)))
	return
}

// ICTInverse applies the inverse irreversible color transform (JPEG 2000 ICT).
func ICTInverse(y, cb, cr int32) (r, g, b int32) {
	r = int32(math.Round(float64(y) + 1.402*float64(cr)))
	g = int32(math.Round(float64(y) - 0.34413*float64(cb) - 0.71414*float64(cr)))
	b = int32(math.Round(float64(y) + 1.772*float64(cb)))
	return
}

// ApplyICTToComponents converts RGB components to YCbCr (ICT) components.
func ApplyICTToComponents(r, g, b []int32) (y, cb, cr []int32) {
	n := len(r)
	y = make([]int32, n)
	cb = make([]int32, n)
	cr = make([]int32, n)
	for i := 0; i < n; i++ {
		y[i], cb[i], cr[i] = ICTForward(r[i], g[i], b[i])
	}
	return
}

// ApplyInverseICTToComponents converts YCbCr (ICT) components to RGB components.
func ApplyInverseICTToComponents(y, cb, cr []int32) (r, g, b []int32) {
	n := len(y)
	r = make([]int32, n)
	g = make([]int32, n)
	b = make([]int32, n)
	for i := 0; i < n; i++ {
		r[i], g[i], b[i] = ICTInverse(y[i], cb[i], cr[i])
	}
	return
}
