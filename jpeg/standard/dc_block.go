package standard

import "encoding/binary"

// FillDCBlock writes the eight rows that the inverse transform produces for a
// block whose coefficients are zero except the DC term: the dequantized DC
// value divided by eight and level shifted, with the transform's rounding.
func FillDCBlock(dc int32, out []byte, stride int) {
	value := ((int(dc) + 4) >> 3) + 128
	if value < 0 {
		value = 0
	} else if value > 255 {
		value = 255
	}
	pattern := uint64(value) * 0x0101010101010101
	for y := 0; y < 8; y++ {
		binary.LittleEndian.PutUint64(out[y*stride:y*stride+8], pattern)
	}
}
