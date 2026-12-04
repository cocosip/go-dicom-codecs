// Package colorspace provides color transform utilities for JPEG 2000.
package colorspace

import "math"

var (
	ictBetaCb   = math.Float32frombits(0x3f107833)
	ictBetaCr   = math.Float32frombits(0x3f3698a6)
	ictGammaCbG = math.Float32frombits(0x3eb032a1)
	ictGammaCrG = math.Float32frombits(0x3f36d1a2)
	ictGammaCbB = math.Float32frombits(0x3fe2d0e5)
	ictGammaCrR = math.Float32frombits(0x3fb374bc)
)

const (
	ictAlphaR float32 = 0.299
	ictAlphaG float32 = 0.587
	ictAlphaB float32 = 0.114
)

// ICTForwardFloat32 matches OpenJPH's scalar gen_ict_forward operation order.
func ICTForwardFloat32(r, g, b float32) (y, cb, cr float32) {
	y = float32Add(float32Add(float32Mul(ictAlphaR, r), float32Mul(ictAlphaG, g)), float32Mul(ictAlphaB, b))
	cb = float32Mul(ictBetaCb, float32Sub(b, y))
	cr = float32Mul(ictBetaCr, float32Sub(r, y))
	return
}

// ICTInverseFloat32 matches OpenJPH's scalar gen_ict_backward operation order.
func ICTInverseFloat32(y, cb, cr float32) (r, g, b float32) {
	g = float32Sub(float32Sub(y, float32Mul(ictGammaCrG, cr)), float32Mul(ictGammaCbG, cb))
	r = float32Add(y, float32Mul(ictGammaCrR, cr))
	b = float32Add(y, float32Mul(ictGammaCbB, cb))
	return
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
