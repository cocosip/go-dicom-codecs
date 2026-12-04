package standard

// IDCT12 performs libjpeg's integer inverse DCT for one dequantized 12-bit
// block, dispatching to the AVX2 kernel when the CPU supports it. Both paths
// reproduce libjpeg bit for bit.
func IDCT12(coef []int32, out []uint16, stride int) {
	if idct12AVX2Available() && len(coef) >= 64 && stride >= 8 && len(out) >= 7*stride+8 {
		idct12AVX2Block(coef, out, stride)
		return
	}
	IDCT12ISlow(coef, out, stride)
}
