package codestreamgen

import "bytes"

// GenerateSimpleJ2K generates a minimal valid JPEG 2000 codestream for testing
// purposes: a single tile, grayscale, no wavelet transform and no entropy
// coding.
func GenerateSimpleJ2K(width, height, bitDepth int) []byte {
	return buildCodestream(shape{
		Width:         width,
		Height:        height,
		BitDepth:      bitDepth,
		Components:    1,
		QuantSteps:    1,
		QuantExponent: uint8(bitDepth + 1),
		TileLength:    func(shape) int { return 20 },
		WriteTileData: func(buf *bytes.Buffer, _ shape) { buf.WriteByte(0x00) },
	})
}
