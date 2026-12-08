// Package colorspace provides color transform utilities for JPEG 2000.
package colorspace

import (
	"math"

	"github.com/cocosip/go-dicom-codecs/jpeg2000/internal/f32"
)

// the reference's inverse ICT coefficients, spelled exactly as mct_decode_real
// does: float32 literals 1.402f, 0.34413f, 0.71414f and 1.772f.
const (
	ictRCr float32 = 1.402
	ictGCb float32 = 0.34413
	ictGCr float32 = 0.71414
	ictBCb float32 = 1.772
)

// the HT engine's bit-exact ICT coefficients for the HT engine.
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

// ICTForwardFloat32 matches the HT engine's scalar gen_ict_forward operation order.
func ICTForwardFloat32(r, g, b float32) (y, cb, cr float32) {
	y = f32.Add(f32.Add(f32.Mul(ictAlphaR, r), f32.Mul(ictAlphaG, g)), f32.Mul(ictAlphaB, b))
	cb = f32.Mul(ictBetaCb, f32.Sub(b, y))
	cr = f32.Mul(ictBetaCr, f32.Sub(r, y))
	return
}

// ICTInverseFloat32 matches the HT engine's scalar gen_ict_backward operation order.
func ICTInverseFloat32(y, cb, cr float32) (r, g, b float32) {
	g = f32.Sub(f32.Sub(y, f32.Mul(ictGammaCrG, cr)), f32.Mul(ictGammaCbG, cb))
	r = f32.Add(y, f32.Mul(ictGammaCrR, cr))
	b = f32.Add(y, f32.Mul(ictGammaCbB, cb))
	return
}

// ICTForwardFloat32Reference matches mct_encode_real's scalar operation
// order: the reference's decimal float32 literals and a separate addition per step.
func ICTForwardFloat32Reference(r, g, b float32) (y, cb, cr float32) {
	y = f32.Add(f32.Add(f32.Mul(r, 0.299), f32.Mul(g, 0.587)), f32.Mul(b, 0.114))
	cb = f32.Add(f32.Add(f32.Mul(r, -0.16875), f32.Mul(g, -0.331260)), f32.Mul(b, 0.5))
	cr = f32.Add(f32.Add(f32.Mul(r, 0.5), f32.Mul(g, -0.41869)), f32.Mul(b, -0.08131))
	return
}

// ICTInverseFloat32Reference matches mct_decode_real's scalar operation
// order and decimal float32 coefficients.
func ICTInverseFloat32Reference(y, cb, cr float32) (r, g, b float32) {
	r = f32.Add(y, f32.Mul(cr, ictRCr))
	g = f32.Sub(f32.Sub(y, f32.Mul(cb, ictGCb)), f32.Mul(cr, ictGCr))
	b = f32.Add(y, f32.Mul(cb, ictBCb))
	return
}

// ApplyInverseICTToFloatComponents converts YCbCr components to RGB in place,
// keeping the reference's float32 domain so samples are rounded exactly once.
func ApplyInverseICTToFloatComponents(y, cb, cr []float32) {
	n := min(len(y), min(len(cb), len(cr)))
	for i := 0; i < n; i++ {
		y[i], cb[i], cr[i] = ICTInverseFloat32Reference(y[i], cb[i], cr[i])
	}
}

// ApplyICTForwardFloat32Reference converts R, G, B to Y, Cb, Cr in place using
// the reference's float32 operation order.
func ApplyICTForwardFloat32Reference(r, g, b []float32) {
	n := min(len(r), min(len(g), len(b)))
	for i := 0; i < n; i++ {
		r[i], g[i], b[i] = ICTForwardFloat32Reference(r[i], g[i], b[i])
	}
}

// ICTForward applies the irreversible color transform (JPEG 2000 ICT).
// This matches reference: no 128 offset; input is already level-shifted.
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
