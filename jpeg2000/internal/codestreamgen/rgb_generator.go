package codestreamgen

import "bytes"

// GenerateRGBJ2K generates a JPEG 2000 codestream with 3 components (RGB).
//
// Parameters:
//   - width, height: Image dimensions
//   - bitDepth: Bits per sample (8, 12, or 16)
//   - numLevels: Number of wavelet decomposition levels (0-6)
func GenerateRGBJ2K(width, height, bitDepth, numLevels int) []byte {
	return buildCodestream(shape{
		Width:         width,
		Height:        height,
		BitDepth:      bitDepth,
		NumLevels:     numLevels,
		Components:    3,
		MCT:           true,
		QuantSteps:    3*numLevels + 1,
		QuantExponent: uint8(bitDepth << 3),
		TileLength:    func(s shape) int { return (s.Width*s.Height*3*2)/8 + 150 },
		WriteTileData: func(buf *bytes.Buffer, _ shape) {
			for comp := 0; comp < 3; comp++ {
				buf.WriteByte(0x00) // empty packet marker
			}
			buf.Write(make([]byte, 100))
		},
	})
}

// GenerateRGBTestImage generates a simple RGB test pattern
// Returns interleaved RGB data [R0,G0,B0,R1,G1,B1,...]
func GenerateRGBTestImage(width, height int) []int32 {
	data := make([]int32, width*height*3)

	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			idx := (y*width + x) * 3

			// Create a simple pattern:
			// - Top-left: Red
			// - Top-right: Green
			// - Bottom-left: Blue
			// - Bottom-right: White
			// With gradients in between

			r := int32((x * 255) / (width - 1))
			g := int32((y * 255) / (height - 1))
			b := int32(((width - 1 - x) * 255) / (width - 1))

			data[idx] = r
			data[idx+1] = g
			data[idx+2] = b
		}
	}

	return data
}

// GenerateRGBComponents generates RGB test image as separate components
// Returns three arrays: [R], [G], [B]
func GenerateRGBComponents(width, height int) (r, g, b []int32) {
	r = make([]int32, width*height)
	g = make([]int32, width*height)
	b = make([]int32, width*height)

	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			idx := y*width + x

			// Red channel: horizontal gradient
			r[idx] = int32((x * 255) / (width - 1))

			// Green channel: vertical gradient
			g[idx] = int32((y * 255) / (height - 1))

			// Blue channel: inverse horizontal gradient
			b[idx] = int32(((width - 1 - x) * 255) / (width - 1))
		}
	}

	return
}

// GenerateSolidColorRGB generates a solid color RGB image
func GenerateSolidColorRGB(width, height int, red, green, blue int32) []int32 {
	data := make([]int32, width*height*3)

	for i := 0; i < width*height; i++ {
		data[i*3] = red
		data[i*3+1] = green
		data[i*3+2] = blue
	}

	return data
}

// GenerateColorBarsRGB generates color bars test pattern
// Standard SMPTE color bars
func GenerateColorBarsRGB(width, height int) []int32 {
	data := make([]int32, width*height*3)

	// 7 color bars: White, Yellow, Cyan, Green, Magenta, Red, Blue
	colors := [][3]int32{
		{255, 255, 255}, // White
		{255, 255, 0},   // Yellow
		{0, 255, 255},   // Cyan
		{0, 255, 0},     // Green
		{255, 0, 255},   // Magenta
		{255, 0, 0},     // Red
		{0, 0, 255},     // Blue
	}

	barWidth := width / 7

	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			barIdx := x / barWidth
			if barIdx >= 7 {
				barIdx = 6
			}

			idx := (y*width + x) * 3
			data[idx] = colors[barIdx][0]
			data[idx+1] = colors[barIdx][1]
			data[idx+2] = colors[barIdx][2]
		}
	}

	return data
}
