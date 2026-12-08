package standard

// jidctint.c keeps two first-pass bits at 8-bit precision and one at 12-bit,
// where the intermediates would otherwise overflow the 32-bit accumulator.
const (
	idctPass1Bits8  = 2
	idctPass1Bits12 = 1
)

// idctISlowValues runs the JPEG reference's integer inverse DCT over one dequantized block
// and leaves the 64 samples, before the level shift, in dst.
func idctISlowValues(coef []int32, dst *[64]int32, pass1Bits uint) {
	var workspace [64]int32
	for x := 0; x < 8; x++ {
		z2 := coef[16+x]
		z3 := coef[48+x]
		z1 := (z2 + z3) * ijgFix0541196100
		tmp2 := z1 - z3*ijgFix1847759065
		tmp3 := z1 + z2*ijgFix0765366865
		z2 = coef[x]
		z3 = coef[32+x]
		tmp0 := (z2 + z3) << ijgConstBits
		tmp1 := (z2 - z3) << ijgConstBits
		tmp10 := tmp0 + tmp3
		tmp13 := tmp0 - tmp3
		tmp11 := tmp1 + tmp2
		tmp12 := tmp1 - tmp2

		tmp0 = coef[56+x]
		tmp1 = coef[40+x]
		tmp2 = coef[24+x]
		tmp3 = coef[8+x]
		z1 = tmp0 + tmp3
		z2 = tmp1 + tmp2
		z3 = tmp0 + tmp2
		z4 := tmp1 + tmp3
		z5 := (z3 + z4) * ijgFix1175875602
		tmp0 *= ijgFix0298631336
		tmp1 *= ijgFix2053119869
		tmp2 *= ijgFix3072711026
		tmp3 *= ijgFix1501321110
		z1 *= -ijgFix0899976223
		z2 *= -ijgFix2562915447
		z3 *= -ijgFix1961570560
		z4 *= -ijgFix0390180644
		z3 += z5
		z4 += z5
		tmp0 += z1 + z3
		tmp1 += z2 + z4
		tmp2 += z2 + z3
		tmp3 += z1 + z4

		workspace[x] = ijgDescale(tmp10+tmp3, ijgConstBits-pass1Bits)
		workspace[56+x] = ijgDescale(tmp10-tmp3, ijgConstBits-pass1Bits)
		workspace[8+x] = ijgDescale(tmp11+tmp2, ijgConstBits-pass1Bits)
		workspace[48+x] = ijgDescale(tmp11-tmp2, ijgConstBits-pass1Bits)
		workspace[16+x] = ijgDescale(tmp12+tmp1, ijgConstBits-pass1Bits)
		workspace[40+x] = ijgDescale(tmp12-tmp1, ijgConstBits-pass1Bits)
		workspace[24+x] = ijgDescale(tmp13+tmp0, ijgConstBits-pass1Bits)
		workspace[32+x] = ijgDescale(tmp13-tmp0, ijgConstBits-pass1Bits)
	}

	for y := 0; y < 8; y++ {
		row := y * 8
		z2 := workspace[row+2]
		z3 := workspace[row+6]
		z1 := (z2 + z3) * ijgFix0541196100
		tmp2 := z1 - z3*ijgFix1847759065
		tmp3 := z1 + z2*ijgFix0765366865
		tmp0 := (workspace[row] + workspace[row+4]) << ijgConstBits
		tmp1 := (workspace[row] - workspace[row+4]) << ijgConstBits
		tmp10 := tmp0 + tmp3
		tmp13 := tmp0 - tmp3
		tmp11 := tmp1 + tmp2
		tmp12 := tmp1 - tmp2

		tmp0 = workspace[row+7]
		tmp1 = workspace[row+5]
		tmp2 = workspace[row+3]
		tmp3 = workspace[row+1]
		z1 = tmp0 + tmp3
		z2 = tmp1 + tmp2
		z3 = tmp0 + tmp2
		z4 := tmp1 + tmp3
		z5 := (z3 + z4) * ijgFix1175875602
		tmp0 *= ijgFix0298631336
		tmp1 *= ijgFix2053119869
		tmp2 *= ijgFix3072711026
		tmp3 *= ijgFix1501321110
		z1 *= -ijgFix0899976223
		z2 *= -ijgFix2562915447
		z3 *= -ijgFix1961570560
		z4 *= -ijgFix0390180644
		z3 += z5
		z4 += z5
		tmp0 += z1 + z3
		tmp1 += z2 + z4
		tmp2 += z2 + z3
		tmp3 += z1 + z4

		shift := ijgConstBits + pass1Bits + 3
		dst[row+0] = ijgDescale(tmp10+tmp3, shift)
		dst[row+7] = ijgDescale(tmp10-tmp3, shift)
		dst[row+1] = ijgDescale(tmp11+tmp2, shift)
		dst[row+6] = ijgDescale(tmp11-tmp2, shift)
		dst[row+2] = ijgDescale(tmp12+tmp1, shift)
		dst[row+5] = ijgDescale(tmp12-tmp1, shift)
		dst[row+3] = ijgDescale(tmp13+tmp0, shift)
		dst[row+4] = ijgDescale(tmp13-tmp0, shift)
	}
}

// IDCTISlow performs the JPEG reference's integer inverse DCT for one 8-bit block.
func IDCTISlow(coef []int32, out []byte, stride int) {
	var values [64]int32
	idctISlowValues(coef, &values, idctPass1Bits8)
	for y := 0; y < 8; y++ {
		for x := 0; x < 8; x++ {
			out[y*stride+x] = byte(Clamp(int(values[y*8+x])+128, 0, 255))
		}
	}
}

// IDCT12ISlow performs the JPEG reference's integer inverse DCT for one 12-bit block.
// It is the same transform as the 8-bit path, shifted to the 12-bit centre.
func IDCT12ISlow(coef []int32, out []uint16, stride int) {
	var values [64]int32
	idctISlowValues(coef, &values, idctPass1Bits12)
	for y := 0; y < 8; y++ {
		for x := 0; x < 8; x++ {
			out[y*stride+x] = uint16(Clamp(int(values[y*8+x])+2048, 0, 4095))
		}
	}
}
