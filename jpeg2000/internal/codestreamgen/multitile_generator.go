package codestreamgen

import "bytes"

// GenerateMultiTileJ2K generates a JPEG 2000 codestream with multiple tiles.
//
// Parameters:
//   - width, height: Image dimensions
//   - tileWidth, tileHeight: Tile dimensions
//   - bitDepth: Bits per sample (8, 12, or 16)
//   - numLevels: Number of wavelet decomposition levels (0-6)
//   - components: Number of components (1=grayscale, 3=RGB)
func GenerateMultiTileJ2K(width, height, tileWidth, tileHeight, bitDepth, numLevels, components int) []byte {
	return buildCodestream(shape{
		Width:         width,
		Height:        height,
		TileWidth:     tileWidth,
		TileHeight:    tileHeight,
		BitDepth:      bitDepth,
		NumLevels:     numLevels,
		Components:    components,
		MCT:           components == 3,
		QuantSteps:    3*numLevels + 1,
		QuantExponent: uint8(bitDepth << 3),
		TileLength: func(s shape) int {
			return (s.TileWidth*s.TileHeight*s.Components*2)/8 + 100
		},
		WriteTileData: func(buf *bytes.Buffer, s shape) {
			for c := 0; c < s.Components; c++ {
				buf.WriteByte(0x00) // empty packet marker
			}
			buf.Write(make([]byte, 50))
		},
	})
}

// Generate2x2TileJ2K generates a simple 2x2 tile grid for testing.
func Generate2x2TileJ2K() []byte {
	return GenerateMultiTileJ2K(512, 512, 256, 256, 8, 0, 1)
}

// Generate3x2TileJ2K generates a 3x2 tile grid.
func Generate3x2TileJ2K() []byte {
	return GenerateMultiTileJ2K(600, 400, 256, 256, 8, 0, 1)
}

// Generate2x2TileRGBJ2K generates a 2x2 tile grid with RGB.
func Generate2x2TileRGBJ2K() []byte {
	return GenerateMultiTileJ2K(512, 512, 256, 256, 8, 0, 3)
}
