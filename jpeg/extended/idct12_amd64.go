//go:build amd64 && !purego

package extended

import (
	"unsafe"

	"github.com/cocosip/go-dicom-codecs/jpeg/standard"
)

// idct12x8AVX2 applies the integer 12-bit inverse DCT to one dequantized
// block and writes 8 rows of 8 uint16 samples at stride.
//
// The kernel keeps 32-bit lanes, like libjpeg-turbo's islow arithmetic for
// 12-bit data; the int64 scalar path remains the reference for coefficient
// magnitudes beyond what a DCT of 12-bit samples produces.
//
//go:noescape
func idct12x8AVX2(coef *[64]int32, out *[64]byte, stride int)

// idct12AVX2Available reports whether the AVX2 12-bit IDCT kernel can be used.
func idct12AVX2Available() bool { return standard.HasAVX2() }

// idct12AVX2 transforms one interior block in place.
func idct12AVX2(coef []int32, dst []byte, rowOffset, rowStride int) {
	idct12x8AVX2((*[64]int32)(unsafe.Pointer(&coef[0])), (*[64]byte)(unsafe.Pointer(&dst[rowOffset])), rowStride)
}
