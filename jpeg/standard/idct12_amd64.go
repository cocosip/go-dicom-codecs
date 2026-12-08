//go:build amd64 && !purego

package standard

import "unsafe"

// IDCT12AVX2 applies the JPEG reference's 12-bit integer inverse DCT to one dequantized
// block and writes 8 rows of 8 uint16 samples, advancing output rows by
// byteStride bytes.
//
//go:noescape
func IDCT12AVX2(coef *[64]int32, out *[64]byte, byteStride int)

func idct12AVX2Available() bool { return HasAVX2() }

func idct12AVX2Block(coef []int32, out []uint16, stride int) {
	IDCT12AVX2((*[64]int32)(unsafe.Pointer(&coef[0])), (*[64]byte)(unsafe.Pointer(&out[0])), 2*stride)
}
