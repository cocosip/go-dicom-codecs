package codestreamgen

import (
	"bytes"
	"encoding/binary"
)

// GenerateSimpleJ2K generates a minimal valid JPEG 2000 codestream
// for testing purposes. This creates the simplest possible JPEG 2000:
// - Single tile
// - Grayscale (1 component)
// - No wavelet transform (0 decomposition levels)
// - No entropy coding (all-zero data)
//
// This is mainly for testing the codestream parser and basic structure.
func GenerateSimpleJ2K(width, height, bitDepth int) []byte {
	buf := bytes.Buffer{}

	// SOC - Start of Codestream
	writeMarker(&buf, 0xFF4F) // SOC

	// SIZ - Image and Tile Size
	writeSIZ(&buf, width, height, bitDepth)

	// COD - Coding Style Default
	writeCOD(&buf, 0) // 0 decomposition levels

	// QCD - Quantization Default
	writeQCD(&buf, bitDepth)

	// SOT - Start of Tile
	writeSOT(&buf, 0, calculateTileLength(width, height))

	// SOD - Start of Data
	writeMarker(&buf, 0xFF93) // SOD

	// Tile data (empty for now - will be minimal placeholder)
	// For 0 decomposition levels and no coding passes, we need minimal data
	writeTileData(&buf, width, height)

	// EOC - End of Codestream
	writeMarker(&buf, 0xFFD9) // EOC

	return buf.Bytes()
}

// writeMarker writes a 2-byte marker
func writeMarker(buf *bytes.Buffer, marker uint16) {
	_ = binary.Write(buf, binary.BigEndian, marker)
}

// writeSIZ writes the SIZ (Image and Tile Size) segment
func writeSIZ(buf *bytes.Buffer, width, height, bitDepth int) {
	writeMarker(buf, 0xFF51) // SIZ marker

	sizData := bytes.Buffer{}

	// Rsiz - Capabilities (0 = baseline)
	_ = binary.Write(&sizData, binary.BigEndian, uint16(0))

	// Xsiz, Ysiz - Image width and height
	_ = binary.Write(&sizData, binary.BigEndian, uint32(width))
	_ = binary.Write(&sizData, binary.BigEndian, uint32(height))

	// XOsiz, YOsiz - Image offset
	_ = binary.Write(&sizData, binary.BigEndian, uint32(0))
	_ = binary.Write(&sizData, binary.BigEndian, uint32(0))

	// XTsiz, YTsiz - Tile width and height (same as image = single tile)
	_ = binary.Write(&sizData, binary.BigEndian, uint32(width))
	_ = binary.Write(&sizData, binary.BigEndian, uint32(height))

	// XTOsiz, YTOsiz - Tile offset
	_ = binary.Write(&sizData, binary.BigEndian, uint32(0))
	_ = binary.Write(&sizData, binary.BigEndian, uint32(0))

	// Csiz - Number of components
	_ = binary.Write(&sizData, binary.BigEndian, uint16(1)) // Grayscale

	// Component 0
	ssiz := uint8(bitDepth - 1) // Bit depth - 1
	_ = binary.Write(&sizData, binary.BigEndian, ssiz)
	_ = binary.Write(&sizData, binary.BigEndian, uint8(1)) // XRsiz - horizontal separation
	_ = binary.Write(&sizData, binary.BigEndian, uint8(1)) // YRsiz - vertical separation

	// Write length
	length := uint16(sizData.Len() + 2) // +2 for length field itself
	_ = binary.Write(buf, binary.BigEndian, length)

	// Write data
	buf.Write(sizData.Bytes())
}

// writeCOD writes the COD (Coding Style Default) segment
func writeCOD(buf *bytes.Buffer, numLevels int) {
	writeMarker(buf, 0xFF52) // COD marker

	codData := bytes.Buffer{}

	// Scod - Coding style
	_ = binary.Write(&codData, binary.BigEndian, uint8(0)) // Default

	// SGcod - Progression order, layers, etc
	_ = binary.Write(&codData, binary.BigEndian, uint8(0))    // Progression order (LRCP)
	_ = binary.Write(&codData, binary.BigEndian, uint16(1))   // Number of layers
	_ = binary.Write(&codData, binary.BigEndian, uint8(0))    // Multiple component transform (none)
	_ = binary.Write(&codData, binary.BigEndian, uint8(numLevels)) // Decomposition levels
	_ = binary.Write(&codData, binary.BigEndian, uint8(4))    // Code-block width (2^(4+2) = 64)
	_ = binary.Write(&codData, binary.BigEndian, uint8(4))    // Code-block height (2^(4+2) = 64)
	_ = binary.Write(&codData, binary.BigEndian, uint8(0))    // Code-block style
	_ = binary.Write(&codData, binary.BigEndian, uint8(1))    // Transformation (5-3 reversible)

	// Write length
	length := uint16(codData.Len() + 2)
	_ = binary.Write(buf, binary.BigEndian, length)

	// Write data
	buf.Write(codData.Bytes())
}

// writeQCD writes the QCD (Quantization Default) segment
func writeQCD(buf *bytes.Buffer, bitDepth int) {
	writeMarker(buf, 0xFF5C) // QCD marker

	qcdData := bytes.Buffer{}

	// Sqcd - Quantization style (no quantization for reversible)
	_ = binary.Write(&qcdData, binary.BigEndian, uint8(0)) // No quantization

	// SPqcd - Quantization step size (just exponent for reversible)
	// For reversible, we just specify the number of guard bits
	exponent := uint8(bitDepth + 1) // Simple exponent
	_ = binary.Write(&qcdData, binary.BigEndian, exponent)

	// Write length
	length := uint16(qcdData.Len() + 2)
	_ = binary.Write(buf, binary.BigEndian, length)

	// Write data
	buf.Write(qcdData.Bytes())
}

// writeSOT writes the SOT (Start of Tile) segment
func writeSOT(buf *bytes.Buffer, tileIndex int, tileLength uint32) {
	writeMarker(buf, 0xFF90) // SOT marker

	// Length
	_ = binary.Write(buf, binary.BigEndian, uint16(10)) // SOT is always 10 bytes

	// Isot - Tile index
	_ = binary.Write(buf, binary.BigEndian, uint16(tileIndex))

	// Psot - Tile-part length (including SOT marker but not SOT marker itself)
	_ = binary.Write(buf, binary.BigEndian, tileLength)

	// TPsot - Tile-part index
	_ = binary.Write(buf, binary.BigEndian, uint8(0))

	// TNsot - Number of tile-parts
	_ = binary.Write(buf, binary.BigEndian, uint8(1))
}

// calculateTileLength calculates the tile-part length
func calculateTileLength(_, _ int) uint32 {
	// SOT marker segment (12 bytes: marker + length + data)
	// SOD marker (2 bytes)
	// Tile data (minimal - just a few bytes for empty packets)
	// Total: approximately 20 bytes for minimal tile
	return uint32(20)
}

// writeTileData writes minimal tile data
func writeTileData(buf *bytes.Buffer, _, _ int) {
	// For the simplest case with 0 decomposition levels:
	// We need to write packet data
	// Each packet has a header and body
	//
	// For an empty packet (all coefficients are zero):
	// - Packet header: 1 bit (header present = 0 for empty)
	// We'll write just a single zero byte to represent an empty packet
	buf.WriteByte(0x00)
}
