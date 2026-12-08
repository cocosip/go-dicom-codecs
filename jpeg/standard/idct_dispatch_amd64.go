//go:build amd64 && !purego

package standard

import "unsafe"

// IDCT8x8 applies the inverse DCT to one dequantized block. The decoder needs
// the JPEG reference's integer transform bit for bit, so the AVX2 kernel performs islow
// rather than a faster approximation, and the scalar path is the same code.
func IDCT8x8(coef []int32, out []byte, stride int) {
	if HasAVX2() && len(coef) >= 64 && stride >= 8 && len(out) >= 7*stride+8 {
		idct8x8AVX2((*[64]int32)(unsafe.Pointer(&coef[0])), (*[64]byte)(unsafe.Pointer(&out[0])), stride)
		return
	}
	IDCTISlow(coef, out, stride)
}
