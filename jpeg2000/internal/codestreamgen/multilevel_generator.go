package codestreamgen

import "bytes"

// GenerateMultilevelJ2K generates a JPEG 2000 codestream with a configurable
// number of wavelet decomposition levels: a single grayscale tile with a
// placeholder payload.
func GenerateMultilevelJ2K(width, height, bitDepth, numLevels int) []byte {
	return buildCodestream(shape{
		Width:         width,
		Height:        height,
		BitDepth:      bitDepth,
		NumLevels:     numLevels,
		Components:    1,
		QuantSteps:    3*numLevels + 1,
		QuantExponent: uint8(bitDepth << 3),
		TileLength:    func(s shape) int { return (s.Width*s.Height*2)/8 + 100 },
		WriteTileData: func(buf *bytes.Buffer, _ shape) {
			buf.Write(make([]byte, 100))
		},
	})
}
