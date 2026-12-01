//go:build amd64 && !purego

package standard

import "unsafe"

// DCTISlow performs the IJG integer forward DCT on one 8x8 block, reading
// 8 rows of stride bytes from input and writing 64 coefficients to coef in
// natural (row) order. It uses the AVX2 kernel when the CPU supports it and
// falls back to the portable integer DCT otherwise.
func DCTISlow(input []byte, stride int, coef []int32) {
	if HasAVX2() && stride >= 8 && len(input) >= 7*stride+8 && len(coef) >= 64 {
		dctAVX2((*[64]byte)(unsafe.Pointer(&input[0])), stride, (*[64]int32)(unsafe.Pointer(&coef[0])))
		return
	}
	dctISlowScalar(input, stride, coef)
}
