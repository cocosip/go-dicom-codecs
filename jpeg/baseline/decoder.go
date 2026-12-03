package baseline

import (
	"fmt"
	"sync"

	"github.com/cocosip/go-dicom-codecs/internal/jpegseg"
	"github.com/cocosip/go-dicom-codecs/jpeg/standard"
)

// samplePool reuses the per-component sample planes across frames.
var samplePool sync.Pool // stores *[]byte

func acquirePlane(n int) []byte {
	if pooled, ok := samplePool.Get().(*[]byte); ok && cap(*pooled) >= n {
		return (*pooled)[:n]
	}
	return make([]byte, n)
}

func releasePlane(plane []byte) {
	if plane != nil {
		full := plane[:cap(plane)]
		samplePool.Put(&full)
	}
}

// Component represents a color component in the image
type Component struct {
	ID              byte   // Component identifier
	H               int    // Horizontal sampling factor
	V               int    // Vertical sampling factor
	Tq              int    // Quantization table selector
	width           int    // Component width in blocks
	height          int    // Component height in blocks
	dcTableSelector int    // DC Huffman table selector
	acTableSelector int    // AC Huffman table selector
	dcPred          int    // DC prediction value
	data            []byte // Decoded component plane, row stride width*8
}

// Decoder represents a JPEG Baseline decoder
type Decoder struct {
	width      int          // Image width
	height     int          // Image height
	components []*Component // Color components
	qtables    [4][64]int32 // Quantization tables
	dcTables   [4]*standard.HuffmanTable
	acTables   [4]*standard.HuffmanTable
	mcuWidth   int // MCU width in blocks
	mcuHeight  int // MCU height in blocks
	restartInt int // Restart interval
	precision  int // Sample precision (bits)
}

// Decode decodes JPEG Baseline data
func Decode(jpegData []byte) (pixelData []byte, width, height, components int, err error) {
	reader := jpegseg.NewReader(jpegData)

	decoder := &Decoder{}

	// Read SOI marker
	marker, err := reader.ReadMarker()
	if err != nil {
		return nil, 0, 0, 0, err
	}
	if marker != jpegseg.MarkerSOI {
		return nil, 0, 0, 0, jpegseg.ErrInvalidSOI
	}

	// Parse JPEG segments
	for {
		marker, err := reader.ReadMarker()
		if err != nil {
			return nil, 0, 0, 0, err
		}

		switch marker {
		case jpegseg.MarkerSOF0:
			if err := decoder.parseSOF(reader); err != nil {
				return nil, 0, 0, 0, err
			}

		case jpegseg.MarkerDQT:
			if err := decoder.parseDQT(reader); err != nil {
				return nil, 0, 0, 0, err
			}

		case jpegseg.MarkerDHT:
			if err := decoder.parseDHT(reader); err != nil {
				return nil, 0, 0, 0, err
			}

		case jpegseg.MarkerDRI:
			if err := decoder.parseDRI(reader); err != nil {
				return nil, 0, 0, 0, err
			}

		case jpegseg.MarkerSOS:
			if err := decoder.parseSOS(reader); err != nil {
				return nil, 0, 0, 0, err
			}
			// Decode scan data
			if err := decoder.decodeScan(reader); err != nil {
				return nil, 0, 0, 0, err
			}
			// After decoding scan, we're done (baseline JPEG has only one scan)
			// Convert to output format
			pixelData = decoder.convertToPixels()
			return pixelData, decoder.width, decoder.height, len(decoder.components), nil

		case jpegseg.MarkerEOI:
			// End of image, convert to output format
			pixelData = decoder.convertToPixels()
			return pixelData, decoder.width, decoder.height, len(decoder.components), nil

		default:
			// Skip unknown markers
			if jpegseg.HasLength(marker) {
				_, err := reader.ReadSegment()
				if err != nil {
					return nil, 0, 0, 0, err
				}
			}
		}
	}
}

// parseSOF parses Start of Frame marker
func (d *Decoder) parseSOF(reader *jpegseg.Reader) error {
	data, err := reader.ReadSegment()
	if err != nil {
		return err
	}

	if len(data) < 6 {
		return jpegseg.ErrInvalidSOF
	}

	d.precision = int(data[0])
	if d.precision != 8 {
		return fmt.Errorf("unsupported precision: %d (only 8-bit supported for baseline)", d.precision)
	}

	d.height = int(data[1])<<8 | int(data[2])
	d.width = int(data[3])<<8 | int(data[4])
	numComponents := int(data[5])

	if d.width <= 0 || d.height <= 0 {
		return jpegseg.ErrInvalidDimensions
	}

	if numComponents != 1 && numComponents != 3 {
		return jpegseg.ErrInvalidComponents
	}

	if len(data) < 6+numComponents*3 {
		return jpegseg.ErrInvalidSOF
	}

	// Parse component specifications
	maxH, maxV := 1, 1
	d.components = make([]*Component, numComponents)

	for i := 0; i < numComponents; i++ {
		offset := 6 + i*3
		comp := &Component{
			ID: data[offset],
			H:  int(data[offset+1] >> 4),
			V:  int(data[offset+1] & 0x0F),
			Tq: int(data[offset+2]),
		}

		if comp.H <= 0 || comp.H > 4 || comp.V <= 0 || comp.V > 4 {
			return jpegseg.ErrInvalidSOF
		}

		if comp.H > maxH {
			maxH = comp.H
		}
		if comp.V > maxV {
			maxV = comp.V
		}

		d.components[i] = comp
	}

	// Calculate component dimensions and MCU size
	d.mcuWidth = maxH * 8
	d.mcuHeight = maxV * 8

	mcuCols := standard.DivCeil(d.width, d.mcuWidth)
	mcuRows := standard.DivCeil(d.height, d.mcuHeight)

	for _, comp := range d.components {
		comp.width = standard.DivCeil(d.width*comp.H, maxH*8)
		comp.height = standard.DivCeil(d.height*comp.V, maxV*8)
		comp.data = acquirePlane(comp.width * 8 * comp.height * 8)
	}

	_ = mcuCols
	_ = mcuRows

	return nil
}

// parseDQT parses Define Quantization Table marker
func (d *Decoder) parseDQT(reader *jpegseg.Reader) error {
	data, err := reader.ReadSegment()
	if err != nil {
		return err
	}

	offset := 0
	for offset < len(data) {
		if offset >= len(data) {
			break
		}

		pqTq := data[offset]
		pq := pqTq >> 4   // Precision (0=8-bit, 1=16-bit)
		tq := pqTq & 0x0F // Table ID

		if tq > 3 {
			return jpegseg.ErrInvalidDQT
		}

		offset++

		if pq == 0 {
			// 8-bit quantization table
			if offset+64 > len(data) {
				return jpegseg.ErrInvalidDQT
			}
			for i := 0; i < 64; i++ {
				d.qtables[tq][standard.ZigZag[i]] = int32(data[offset+i])
			}
			offset += 64
		} else {
			// 16-bit quantization table
			if offset+128 > len(data) {
				return jpegseg.ErrInvalidDQT
			}
			for i := 0; i < 64; i++ {
				d.qtables[tq][standard.ZigZag[i]] = int32(data[offset+i*2])<<8 | int32(data[offset+i*2+1])
			}
			offset += 128
		}
	}

	return nil
}

// parseDHT parses Define Huffman Table marker
func (d *Decoder) parseDHT(reader *jpegseg.Reader) error {
	data, err := reader.ReadSegment()
	if err != nil {
		return err
	}

	offset := 0
	for offset < len(data) {
		if offset >= len(data) {
			break
		}

		tcTh := data[offset]
		tc := tcTh >> 4   // Table class (0=DC, 1=AC)
		th := tcTh & 0x0F // Table ID

		if th > 3 {
			return jpegseg.ErrInvalidDHT
		}

		offset++

		// Read the number of codes for each length
		table := &standard.HuffmanTable{}
		totalCodes := 0
		for i := 0; i < 16; i++ {
			if offset >= len(data) {
				return jpegseg.ErrInvalidDHT
			}
			table.Bits[i] = int(data[offset])
			totalCodes += table.Bits[i]
			offset++
		}

		// Read the symbol values
		if offset+totalCodes > len(data) {
			return jpegseg.ErrInvalidDHT
		}
		table.Values = make([]byte, totalCodes)
		copy(table.Values, data[offset:offset+totalCodes])
		offset += totalCodes

		// Build the table
		if err := table.Build(); err != nil {
			return err
		}

		// Store the table
		if tc == 0 {
			d.dcTables[th] = table
		} else {
			table.BuildACLookup()
			d.acTables[th] = table
		}
	}

	return nil
}

// parseDRI parses Define Restart Interval marker
func (d *Decoder) parseDRI(reader *jpegseg.Reader) error {
	data, err := reader.ReadSegment()
	if err != nil {
		return err
	}

	if len(data) != 2 {
		return jpegseg.ErrInvalidData
	}

	d.restartInt = int(data[0])<<8 | int(data[1])
	return nil
}

// parseSOS parses Start of Scan marker
func (d *Decoder) parseSOS(reader *jpegseg.Reader) error {
	data, err := reader.ReadSegment()
	if err != nil {
		return err
	}

	if len(data) < 1 {
		return jpegseg.ErrInvalidSOS
	}

	ns := int(data[0]) // Number of components in scan
	if len(data) < 1+ns*2+3 {
		return jpegseg.ErrInvalidSOS
	}

	// Parse component selectors
	for i := 0; i < ns; i++ {
		cs := data[1+i*2]      // Component selector
		tdTa := data[1+i*2+1]  // DC and AC table selectors
		td := int(tdTa >> 4)   // DC table
		ta := int(tdTa & 0x0F) // AC table

		// Find the component
		var comp *Component
		for _, c := range d.components {
			if c.ID == cs {
				comp = c
				break
			}
		}

		if comp == nil {
			return jpegseg.ErrInvalidSOS
		}

		comp.dcTableSelector = td
		comp.acTableSelector = ta
	}

	// Skip spectral selection and successive approximation
	// (not used in baseline sequential)

	return nil
}

// decodeScan decodes the scan data
func (d *Decoder) decodeScan(reader *jpegseg.Reader) error {
	scan := reader.ReadEntropySegment()
	huffDec := standard.NewHuffmanDecoder(scan)

	// Decode MCUs
	mcuCols := standard.DivCeil(d.width, d.mcuWidth)
	mcuRows := standard.DivCeil(d.height, d.mcuHeight)

	for mcuY := 0; mcuY < mcuRows; mcuY++ {
		for mcuX := 0; mcuX < mcuCols; mcuX++ {
			// Decode each component in the MCU
			for _, comp := range d.components {
				for v := 0; v < comp.V; v++ {
					for h := 0; h < comp.H; h++ {
						if err := d.decodeBlock(huffDec, comp, mcuX*comp.H+h, mcuY*comp.V+v); err != nil {
							return err
						}
					}
				}
			}
		}
	}

	return nil
}

// decodeBlock decodes a single 8x8 block
func (d *Decoder) decodeBlock(huffDec *standard.HuffmanDecoder, comp *Component, blockX, blockY int) error {
	dcTable := d.dcTables[comp.dcTableSelector]
	if dcTable == nil {
		return jpegseg.ErrInvalidDHT
	}
	acTable := d.acTables[comp.acTableSelector]
	if acTable == nil {
		return jpegseg.ErrInvalidDHT
	}

	var coef [64]int32
	dcPred, acZero, err := huffDec.DecodeBlock(dcTable, acTable, &d.qtables[comp.Tq], comp.dcPred, coef[:])
	if err != nil {
		return err
	}
	comp.dcPred = dcPred

	stride := comp.width * 8
	blockOffset := blockY*8*stride + blockX*8
	if blockOffset+7*stride+8 > len(comp.data) {
		// Block is outside the component data, skip it
		return nil
	}

	if acZero {
		// A block whose coefficients are all zero except the DC term is a flat
		// square, so the transform would only repeat one value.
		standard.FillDCBlock(coef[0], comp.data[blockOffset:], stride)
		return nil
	}

	standard.IDCT8x8(coef[:], comp.data[blockOffset:], stride)

	return nil
}

// componentPlane returns the component's de-blockified plane.
func componentPlane(comp *Component) []byte {
	return comp.data
}

// convertToPixels converts component data to interleaved pixel data
func (d *Decoder) convertToPixels() []byte {
	numComponents := len(d.components)
	pixelData := make([]byte, d.width*d.height*numComponents)

	if numComponents == 1 {
		comp := d.components[0]
		// Without padding the plane is already the output buffer.
		if comp.width*8 == d.width && comp.height*8 == d.height {
			return comp.data
		}
		plane := componentPlane(comp)
		planeWidth := comp.width * 8
		for y := 0; y < d.height; y++ {
			copy(pixelData[y*d.width:(y+1)*d.width], plane[y*planeWidth:y*planeWidth+d.width])
		}
		releasePlane(plane)
		return pixelData
	}

	maxH, maxV := 1, 1
	for _, comp := range d.components {
		if comp.H > maxH {
			maxH = comp.H
		}
		if comp.V > maxV {
			maxV = comp.V
		}
	}
	yPlane, cbPlane, crPlane := componentPlane(d.components[0]), componentPlane(d.components[1]), componentPlane(d.components[2])
	yWidth, cbWidth, crWidth := d.components[0].width*8, d.components[1].width*8, d.components[2].width*8

	if maxV == 1 && maxH == 2 && d.components[1].H == 1 && d.components[2].H == 1 {
		if hasAVX2() {
			d.convertPixels422AVX2(yPlane, cbPlane, crPlane, yWidth, cbWidth, crWidth, pixelData)
		} else {
			d.convertPixels422(yPlane, cbPlane, crPlane, yWidth, cbWidth, crWidth, pixelData)
		}
		d.releasePlanes()
		return pixelData
	}
	if maxH == 1 && maxV == 1 {
		if hasAVX2() {
			d.convertPixels444AVX2(yPlane, cbPlane, crPlane, yWidth, cbWidth, crWidth, pixelData)
		} else {
			d.convertPixelsIdentity(yPlane, cbPlane, crPlane, yWidth, cbWidth, crWidth, pixelData)
		}
		d.releasePlanes()
		return pixelData
	}

	// Generic resampling for the remaining sampling layouts.
	xmap := make([][]int, numComponents)
	for i, comp := range d.components {
		xmap[i] = make([]int, d.width)
		for x := 0; x < d.width; x++ {
			xmap[i][x] = (x * comp.H) / maxH
		}
	}
	yMap, cbMap, crMap := xmap[0], xmap[1], xmap[2]
	for y := 0; y < d.height; y++ {
		yRow := yPlane[(y*d.components[0].V/maxV)*yWidth:]
		cbRow := cbPlane[(y*d.components[1].V/maxV)*cbWidth:]
		crRow := crPlane[(y*d.components[2].V/maxV)*crWidth:]
		out := pixelData[y*d.width*3:]
		for x := 0; x < d.width; x++ {
			yy := int(yRow[yMap[x]])
			cb, cr := cbRow[cbMap[x]], crRow[crMap[x]]
			out[x*3] = clampToByte(yy + int(ycbcrCrR[cr]))
			out[x*3+1] = clampToByte(yy + int(ycbcrCbG[cb]) + int(ycbcrCrG[cr]))
			out[x*3+2] = clampToByte(yy + int(ycbcrCbB[cb]))
		}
	}

	d.releasePlanes()
	return pixelData
}

// releasePlanes returns the component planes to the reuse pool.
func (d *Decoder) releasePlanes() {
	for _, comp := range d.components {
		releasePlane(comp.data)
		comp.data = nil
	}
}

// convertPixelsIdentity converts 4:4:4 planes to RGB without resampling.
func (d *Decoder) convertPixelsIdentity(yPlane, cbPlane, crPlane []byte, yWidth, cbWidth, crWidth int, pixelData []byte) {
	for y := 0; y < d.height; y++ {
		yRow := yPlane[y*yWidth:]
		cbRow := cbPlane[y*cbWidth:]
		crRow := crPlane[y*crWidth:]
		out := pixelData[y*d.width*3:]
		for x := 0; x < d.width; x++ {
			yy := int(yRow[x])
			cb, cr := cbRow[x], crRow[x]
			out[x*3] = clampToByte(yy + int(ycbcrCrR[cr]))
			out[x*3+1] = clampToByte(yy + int(ycbcrCbG[cb]) + int(ycbcrCrG[cr]))
			out[x*3+2] = clampToByte(yy + int(ycbcrCbB[cb]))
		}
	}
}

var (
	ycbcrCrR [256]int32
	ycbcrCbB [256]int32
	ycbcrCrG [256]int32
	ycbcrCbG [256]int32
)

func init() {
	for i := 0; i < 256; i++ {
		v := int32(i - 128)
		ycbcrCrR[i] = (91881 * v) >> 16
		ycbcrCbB[i] = (116130 * v) >> 16
		ycbcrCrG[i] = (-46802 * v) >> 16
		ycbcrCbG[i] = (-22554 * v) >> 16
	}
}

// clampToByte clamps a converted sample to the 8-bit range.
func clampToByte(v int) byte {
	return byte(min(max(v, 0), 255))
}

// convertPixels422 converts 4:2:2 planes: two luma samples share one chroma
// sample per row.
func (d *Decoder) convertPixels422(yPlane, cbPlane, crPlane []byte, yWidth, cbWidth, crWidth int, pixelData []byte) {
	for y := 0; y < d.height; y++ {
		yRow := yPlane[y*yWidth:]
		cbRow := cbPlane[y*cbWidth:]
		crRow := crPlane[y*crWidth:]
		out := pixelData[y*d.width*3:]
		x := 0
		for ; x+1 < d.width; x += 2 {
			cb, cr := cbRow[x>>1], crRow[x>>1]
			rAdd := int(ycbcrCrR[cr])
			gAdd := int(ycbcrCbG[cb]) + int(ycbcrCrG[cr])
			bAdd := int(ycbcrCbB[cb])
			y0, y1 := int(yRow[x]), int(yRow[x+1])
			out[x*3] = clampToByte(y0 + rAdd)
			out[x*3+1] = clampToByte(y0 + gAdd)
			out[x*3+2] = clampToByte(y0 + bAdd)
			out[x*3+3] = clampToByte(y1 + rAdd)
			out[x*3+4] = clampToByte(y1 + gAdd)
			out[x*3+5] = clampToByte(y1 + bAdd)
		}
		if x < d.width {
			cb, cr := cbRow[x>>1], crRow[x>>1]
			y0 := int(yRow[x])
			out[x*3] = clampToByte(y0 + int(ycbcrCrR[cr]))
			out[x*3+1] = clampToByte(y0 + int(ycbcrCbG[cb]) + int(ycbcrCrG[cr]))
			out[x*3+2] = clampToByte(y0 + int(ycbcrCbB[cb]))
		}
	}
}
