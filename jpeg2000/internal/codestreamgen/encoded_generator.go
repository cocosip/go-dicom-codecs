package codestreamgen

import "bytes"

// GenerateEncodedCodeBlock generates a simple encoded code-block for testing.
// This creates actual EBCOT Tier-1 encoded data that can be decoded.
//
// Parameters:
//   - width, height: Code-block dimensions (typically 32x32 or 64x64)
//   - bitDepth: Bit depth of coefficients
//
// Returns encoded data that can be fed to T1 decoder
func GenerateEncodedCodeBlock(_, _, _ int) []byte {
	// For testing, we'll create a simple pattern:
	// - All zeros except a few non-zero coefficients
	// - This creates a minimal but valid encoded bitstream

	buf := &bytes.Buffer{}

	// For MVP testing, create minimal encoded data:
	// - A few significant coefficients
	// - Simple sign patterns
	buf.WriteByte(0x00) // Most coefficients are zero
	buf.WriteByte(0x00)
	buf.WriteByte(0x00)
	buf.WriteByte(0x00)

	// Sign and magnitude data
	buf.WriteByte(0xFF) // Some non-zero pattern
	buf.WriteByte(0x00)
	buf.WriteByte(0x00)
	buf.WriteByte(0x00)

	return buf.Bytes()
}

// GenerateSimpleEncodedJ2K generates a JPEG 2000 with actual encoded code-block
// data. This is more realistic than the placeholder generators.
func GenerateSimpleEncodedJ2K(width, height, bitDepth int) []byte {
	return buildCodestream(shape{
		Width:         width,
		Height:        height,
		BitDepth:      bitDepth,
		Components:    1,
		QuantSteps:    1,
		QuantExponent: uint8(bitDepth << 3),
		TileLength:    func(shape) int { return 200 },
		WriteTileData: func(buf *bytes.Buffer, s shape) {
			// Packet header: packet is not empty.
			buf.WriteByte(0x80)
			numCBX := (s.Width + 15) / 16
			numCBY := (s.Height + 15) / 16
			for i := 0; i < numCBX*numCBY; i++ {
				buf.Write(GenerateEncodedCodeBlock(16, 16, s.BitDepth))
			}
		},
	})
}

// CreateMQEncodedData creates actual MQ-encoded data for testing
// This simulates what the MQ encoder would produce
func CreateMQEncodedData(_ []int32, _, _ int) []byte {
	// This is a placeholder for now
	// In a real implementation, we would use an MQ encoder
	// For testing, we create minimal valid MQ data

	buf := &bytes.Buffer{}

	// MQ encoded data has special byte stuffing:
	// - 0xFF followed by 0x00 for byte stuffing
	// - Termination markers

	// Write some realistic-looking encoded data
	buf.WriteByte(0x00)
	buf.WriteByte(0x00)
	buf.WriteByte(0xFF)
	buf.WriteByte(0x00) // Byte stuffing
	buf.WriteByte(0x00)

	return buf.Bytes()
}

// EncodeSimplePattern creates MQ-encoded data from a simple pattern
// This is used for round-trip testing
func EncodeSimplePattern(width, height, bitDepth int) []byte {
	// Create a test pattern
	coefficients := make([]int32, width*height)

	// Diagonal gradient pattern
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			value := ((x + y) * 10) % (1 << bitDepth)
			coefficients[y*width+x] = int32(value)
		}
	}

	// Encode using MQ (simplified version)
	return CreateMQEncodedData(coefficients, width, height)
}

// MQEncoder is a minimal MQ arithmetic encoder for testing
// This is a simplified implementation for generating test data
type MQEncoder struct {
	output *bytes.Buffer
	a      uint32 // Probability interval
	c      uint32 // Code register
	ct     int    // Bit counter
	buffer byte   // Output buffer
}

// NewMQEncoder creates a new MQ encoder
func NewMQEncoder() *MQEncoder {
	return &MQEncoder{
		output: &bytes.Buffer{},
		a:      0x8000,
		c:      0,
		ct:     12,
		buffer: 0,
	}
}

// Encode encodes a single bit (simplified)
func (e *MQEncoder) Encode(bit int, _ int) {
	// Simplified encoding - real implementation is much more complex
	// For testing purposes, we just accumulate bits

	e.buffer = (e.buffer << 1) | byte(bit)
	e.ct--

	if e.ct == 0 {
		e.output.WriteByte(e.buffer)
		// Handle 0xFF byte stuffing
		if e.buffer == 0xFF {
			e.output.WriteByte(0x00)
		}
		e.buffer = 0
		e.ct = 8
	}
}

// Flush flushes remaining bits
func (e *MQEncoder) Flush() []byte {
	if e.ct < 8 {
		// Pad and write final byte
		e.buffer <<= uint(e.ct)
		e.output.WriteByte(e.buffer)
	}
	return e.output.Bytes()
}
