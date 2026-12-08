package standard

// The YCbCr to RGB tables are the JPEG reference's build_ycc_rgb_table (jdcolor.c). The R
// and B entries are descaled already; the G entries stay scaled by 2^16 because
// JPEG reference adds the two before rounding, once.
var (
	yccCrR [256]int32 // nearest int to 1.40200 * (i-128)
	yccCbB [256]int32 // nearest int to 1.77200 * (i-128)
	yccCrG [256]int32 // -0.71414 * (i-128), scaled by 2^16
	yccCbG [256]int32 // -0.34414 * (i-128) + 2^15, scaled by 2^16
)

func init() {
	for i := 0; i < 256; i++ {
		x := int32(i - 128)
		yccCrR[i] = (91881*x + 32768) >> 16
		yccCbB[i] = (116130*x + 32768) >> 16
		yccCrG[i] = -46802 * x
		yccCbG[i] = -22554*x + 32768
	}
}

// YCbCrPixel writes the JPEG reference's YCbCr to RGB conversion for one pixel. Only the
// green channel shifts here, because JPEG reference adds its two scaled terms first.
func YCbCrPixel(out []byte, y, cb, cr byte) {
	out[0] = byte(Clamp(int(y)+int(yccCrR[cr]), 0, 255))
	out[1] = byte(Clamp(int(y)+int((yccCbG[cb]+yccCrG[cr])>>16), 0, 255))
	out[2] = byte(Clamp(int(y)+int(yccCbB[cb]), 0, 255))
}

// YCbCrToRGB converts one row of luma and full-width chroma samples to
// interleaved RGB. Chroma must already be at luma width, so 4:2:2 callers
// expand it first.
func YCbCrToRGB(y, cb, cr, out []byte) {
	full := 0
	if HasAVX2() && len(y) >= 8 {
		full = len(y) &^ 7
		yCbCrRow(y[:full], cb[:full], cr[:full], out[:3*full])
	}
	for x := full; x < len(y); x++ {
		YCbCrPixel(out[3*x:], y[x], cb[x], cr[x])
	}
}
