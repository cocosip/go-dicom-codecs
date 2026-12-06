package codestreamgen

import (
	"bytes"
	"encoding/binary"
)

// shape describes one synthetic codestream: geometry, coding style, the QCD
// subband table, and the placeholder tile payload. Every generator is a table
// entry, so SIZ/COD/QCD/SOT assembly exists once.
type shape struct {
	Width, Height         int
	TileWidth, TileHeight int // 0 means a single tile covering the image
	BitDepth              int
	NumLevels             int
	Components            int
	MCT                   bool
	QuantSteps            int   // QCD step entries: 3*NumLevels+1 for reversible
	QuantExponent         uint8 // QCD exponent byte
	TileLength            func(s shape) int
	WriteTileData         func(buf *bytes.Buffer, s shape)
}

func buildCodestream(s shape) []byte {
	buf := &bytes.Buffer{}

	writeTestMarker(buf, 0xFF4F) // SOC
	writeTestSIZ(buf, s)
	writeTestCOD(buf, s)
	writeTestQCD(buf, s)

	tileWidth, tileHeight := s.TileWidth, s.TileHeight
	if tileWidth == 0 {
		tileWidth = s.Width
	}
	if tileHeight == 0 {
		tileHeight = s.Height
	}
	numTilesX := (s.Width + tileWidth - 1) / tileWidth
	numTilesY := (s.Height + tileHeight - 1) / tileHeight
	for tileIdx := 0; tileIdx < numTilesX*numTilesY; tileIdx++ {
		writeTestSOT(buf, tileIdx, s.TileLength(s))
		writeTestMarker(buf, 0xFF93) // SOD
		s.WriteTileData(buf, s)
	}

	writeTestMarker(buf, 0xFFD9) // EOC
	return buf.Bytes()
}

// writeTestMarker writes a 2-byte marker.
func writeTestMarker(buf *bytes.Buffer, marker uint16) {
	_ = binary.Write(buf, binary.BigEndian, marker)
}

func writeTestSIZ(buf *bytes.Buffer, s shape) {
	writeTestMarker(buf, 0xFF51) // SIZ

	sizData := &bytes.Buffer{}
	_ = binary.Write(sizData, binary.BigEndian, uint16(0)) // Rsiz
	_ = binary.Write(sizData, binary.BigEndian, uint32(s.Width))
	_ = binary.Write(sizData, binary.BigEndian, uint32(s.Height))
	_ = binary.Write(sizData, binary.BigEndian, uint32(0)) // XOsiz
	_ = binary.Write(sizData, binary.BigEndian, uint32(0)) // YOsiz
	tileWidth, tileHeight := s.TileWidth, s.TileHeight
	if tileWidth == 0 {
		tileWidth = s.Width
	}
	if tileHeight == 0 {
		tileHeight = s.Height
	}
	_ = binary.Write(sizData, binary.BigEndian, uint32(tileWidth))
	_ = binary.Write(sizData, binary.BigEndian, uint32(tileHeight))
	_ = binary.Write(sizData, binary.BigEndian, uint32(0)) // XTOsiz
	_ = binary.Write(sizData, binary.BigEndian, uint32(0)) // YTOsiz
	_ = binary.Write(sizData, binary.BigEndian, uint16(s.Components))

	ssiz := uint8(s.BitDepth - 1)
	for i := 0; i < s.Components; i++ {
		_ = binary.Write(sizData, binary.BigEndian, ssiz)
		_ = binary.Write(sizData, binary.BigEndian, uint8(1)) // XRsiz
		_ = binary.Write(sizData, binary.BigEndian, uint8(1)) // YRsiz
	}

	_ = binary.Write(buf, binary.BigEndian, uint16(sizData.Len()+2))
	buf.Write(sizData.Bytes())
}

func writeTestCOD(buf *bytes.Buffer, s shape) {
	writeTestMarker(buf, 0xFF52) // COD

	codData := &bytes.Buffer{}
	_ = binary.Write(codData, binary.BigEndian, uint8(0))           // Scod
	_ = binary.Write(codData, binary.BigEndian, uint8(0))           // LRCP
	_ = binary.Write(codData, binary.BigEndian, uint16(1))          // 1 layer
	_ = binary.Write(codData, binary.BigEndian, boolByte(s.MCT))    // MCT
	_ = binary.Write(codData, binary.BigEndian, uint8(s.NumLevels)) // decompositions
	_ = binary.Write(codData, binary.BigEndian, uint8(4))           // code-block width
	_ = binary.Write(codData, binary.BigEndian, uint8(4))           // code-block height
	_ = binary.Write(codData, binary.BigEndian, uint8(0))           // code-block style
	_ = binary.Write(codData, binary.BigEndian, uint8(1))           // 5-3 reversible

	_ = binary.Write(buf, binary.BigEndian, uint16(codData.Len()+2))
	buf.Write(codData.Bytes())
}

func writeTestQCD(buf *bytes.Buffer, s shape) {
	writeTestMarker(buf, 0xFF5C) // QCD

	qcdData := &bytes.Buffer{}
	_ = binary.Write(qcdData, binary.BigEndian, uint8(0)) // no quantization
	for i := 0; i < s.QuantSteps; i++ {
		_ = binary.Write(qcdData, binary.BigEndian, s.QuantExponent)
	}

	_ = binary.Write(buf, binary.BigEndian, uint16(qcdData.Len()+2))
	buf.Write(qcdData.Bytes())
}

func writeTestSOT(buf *bytes.Buffer, tileIdx, tileLength int) {
	writeTestMarker(buf, 0xFF90) // SOT
	_ = binary.Write(buf, binary.BigEndian, uint16(10))
	_ = binary.Write(buf, binary.BigEndian, uint16(tileIdx))
	_ = binary.Write(buf, binary.BigEndian, uint32(tileLength))
	_ = binary.Write(buf, binary.BigEndian, uint8(0)) // TPsot
	_ = binary.Write(buf, binary.BigEndian, uint8(1)) // TNsot
}

func boolByte(b bool) uint8 {
	if b {
		return 1
	}
	return 0
}
