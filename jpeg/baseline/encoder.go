package baseline

import (
	"bytes"
	"math/bits"
	"sync"

	"github.com/cocosip/go-dicom-codecs/internal/jpegseg"
	"github.com/cocosip/go-dicom-codecs/jpeg/standard"
)

// coefsPool reuses the quantized-coefficient cache across frames; for large
// frames it is tens of megabytes of short-lived memory.
var coefsPool sync.Pool // stores *[]int32

func acquireCoefs(n int) []int32 {
	if pooled, ok := coefsPool.Get().(*[]int32); ok && cap(*pooled) >= n {
		return (*pooled)[:n]
	}
	return make([]int32, n)
}

func releaseCoefs(coefs []int32) {
	if coefs != nil {
		full := coefs[:cap(coefs)]
		coefsPool.Put(&full)
	}
}

// planePool reuses the full-resolution and subsampled color planes.
var planePool sync.Pool

func acquireYCbCr(yLen, cLen int) *YCbCrData {
	if pooled, ok := planePool.Get().(*YCbCrData); ok &&
		cap(pooled.Y) >= yLen && cap(pooled.Cb) >= cLen && cap(pooled.Cr) >= cLen {
		return &YCbCrData{Y: pooled.Y[:yLen], Cb: pooled.Cb[:cLen], Cr: pooled.Cr[:cLen]}
	}
	return &YCbCrData{Y: make([]byte, yLen), Cb: make([]byte, cLen), Cr: make([]byte, cLen)}
}

func releaseYCbCr(data *YCbCrData) {
	if data != nil {
		planePool.Put(data)
	}
}

// Encoder represents a JPEG Baseline encoder
type Encoder struct {
	width      int
	height     int
	components int
	quality    int

	qtables   [2][64]int32
	qdivisors [2][64]uint32 // qtables scaled by 8, the IJG quantization step
	qmagic    [2][64]uint64 // reciprocal magic numbers for qdivisors
	dcTables  [2]*standard.HuffmanTable
	acTables  [2]*standard.HuffmanTable
	dcCodes   [2][]standard.HuffmanCode
	acCodes   [2][]standard.HuffmanCode
	// lastNZ holds, per block, the last zigzag index with a nonzero coefficient.
	lastNZ []int32

	// coefs caches the quantized coefficients of every block in scan order,
	// so the DCT runs once instead of once per Huffman pass.
	coefs []int32
	ycbcr *YCbCrData
	// freq accumulates the symbol frequencies while the blocks are quantized.
	freq huffmanFrequencies
	// optimizeHuffman selects image-specific Huffman tables over the standard
	// IJG tables that the reference encoder uses.
	optimizeHuffman bool
}

// Encode encodes pixel data to JPEG Baseline format
// components: 1 for grayscale, 3 for RGB
// quality: 1-100, where 100 is best quality
func Encode(pixelData []byte, width, height, components, quality int) ([]byte, error) {
	return EncodeWithOptions(pixelData, width, height, components, quality, Options{OptimizeHuffmanTables: true})
}

// Options controls optional baseline encoder behavior.
type Options struct {
	// OptimizeHuffmanTables builds image-specific Huffman tables, which shrink
	// the stream at the cost of an extra statistics pass. The reference
	// encoder uses the standard tables, so benchmarks align on false.
	OptimizeHuffmanTables bool
}

// EncodeWithOptions encodes pixel data with explicit options.
func EncodeWithOptions(pixelData []byte, width, height, components, quality int, opts Options) ([]byte, error) {
	if width <= 0 || height <= 0 {
		return nil, jpegseg.ErrInvalidDimensions
	}

	if components != 1 && components != 3 {
		return nil, jpegseg.ErrInvalidComponents
	}

	if quality < 1 || quality > 100 {
		return nil, jpegseg.ErrInvalidQuality
	}

	if len(pixelData) < width*height*components {
		return nil, jpegseg.ErrBufferTooSmall
	}

	enc := &Encoder{
		width:           width,
		height:          height,
		components:      components,
		quality:         quality,
		optimizeHuffman: opts.OptimizeHuffmanTables,
	}

	// Initialize quantization tables
	enc.qtables[0] = standard.ScaleQuantTable(standard.DefaultLuminanceQuantTable, quality)
	enc.qtables[1] = standard.ScaleQuantTable(standard.DefaultChrominanceQuantTable, quality)
	for t := 0; t < 2; t++ {
		enc.prepareQuantTable(t)
	}

	// The Huffman tables are optimized below, so no standard table is built.
	enc.computeCoefficients(pixelData)
	defer releaseCoefs(enc.coefs)
	defer releaseYCbCr(enc.ycbcr)
	if enc.optimizeHuffman {
		enc.optimizeHuffmanTables()
	} else {
		if err := enc.useStandardHuffmanTables(); err != nil {
			return nil, err
		}
	}

	var buf bytes.Buffer
	writer := jpegseg.NewWriter(&buf)

	// Write SOI
	if err := writer.WriteMarker(jpegseg.MarkerSOI); err != nil {
		return nil, err
	}

	if err := writer.WriteJFIFAPP0(); err != nil {
		return nil, err
	}

	// Write DQT
	if err := enc.writeDQT(writer); err != nil {
		return nil, err
	}

	// Write SOF0.
	if err := enc.writeSOF0(writer); err != nil {
		return nil, err
	}

	// Write DHT
	if err := enc.writeDHT(writer); err != nil {
		return nil, err
	}

	// Write SOS and scan data
	if err := enc.writeSOS(writer, pixelData); err != nil {
		return nil, err
	}

	// Write EOI
	if err := writer.WriteMarker(jpegseg.MarkerEOI); err != nil {
		return nil, err
	}

	return buf.Bytes(), nil
}

// writeDQT writes Define Quantization Table segments
func (enc *Encoder) writeDQT(writer *jpegseg.Writer) error {
	numTables := 1
	if enc.components == 3 {
		numTables = 2
	}

	for i := 0; i < numTables; i++ {
		data := make([]byte, 1+64)
		data[0] = byte(i) // Precision=0 (8-bit), Table ID=i

		// Write in zigzag order
		for j := 0; j < 64; j++ {
			data[1+j] = byte(enc.qtables[i][standard.ZigZag[j]])
		}

		if err := writer.WriteSegment(jpegseg.MarkerDQT, data); err != nil {
			return err
		}
	}

	return nil
}

// writeSOF0 writes Start of Frame (Baseline DCT).
func (enc *Encoder) writeSOF0(writer *jpegseg.Writer) error {
	data := make([]byte, 6+enc.components*3)

	data[0] = 8                     // Precision: 8 bits
	data[1] = byte(enc.height >> 8) // Height high byte
	data[2] = byte(enc.height)      // Height low byte
	data[3] = byte(enc.width >> 8)  // Width high byte
	data[4] = byte(enc.width)       // Width low byte
	data[5] = byte(enc.components)  // Number of components

	if enc.components == 1 {
		// Grayscale
		data[6] = 1    // Component ID, as jpeg_set_colorspace assigns it
		data[7] = 0x11 // Sampling factors: 1x1
		data[8] = 0    // Quantization table 0
	} else {
		// YCbCr 4:2:2 sampling, matching the reference encoder's lossy color
		// default (TJSAMP_422).
		// Y component
		data[6] = 1    // Component ID
		data[7] = 0x21 // Sampling factors: 2x1
		data[8] = 0    // Quantization table 0

		// Cb component
		data[9] = 2     // Component ID
		data[10] = 0x11 // Sampling factors: 1x1
		data[11] = 1    // Quantization table 1

		// Cr component
		data[12] = 3    // Component ID
		data[13] = 0x11 // Sampling factors: 1x1
		data[14] = 1    // Quantization table 1
	}

	return writer.WriteSegment(jpegseg.MarkerSOF0, data)
}

// writeDHT writes Define Huffman Table segments
func (enc *Encoder) writeDHT(writer *jpegseg.Writer) error {
	tables := []struct {
		class byte
		id    byte
		table *standard.HuffmanTable
	}{
		{0, 0, enc.dcTables[0]}, // DC table 0 (luminance)
		{1, 0, enc.acTables[0]}, // AC table 0 (luminance)
	}

	if enc.components == 3 {
		tables = append(tables,
			struct {
				class byte
				id    byte
				table *standard.HuffmanTable
			}{0, 1, enc.dcTables[1]}, // DC table 1 (chrominance)
			struct {
				class byte
				id    byte
				table *standard.HuffmanTable
			}{1, 1, enc.acTables[1]}, // AC table 1 (chrominance)
		)
	}

	for _, t := range tables {
		totalValues := 0
		for _, count := range t.table.Bits {
			totalValues += count
		}

		data := make([]byte, 1+16+totalValues)
		data[0] = (t.class << 4) | t.id

		for i := 0; i < 16; i++ {
			data[1+i] = byte(t.table.Bits[i])
		}

		copy(data[17:], t.table.Values)

		if err := writer.WriteSegment(jpegseg.MarkerDHT, data); err != nil {
			return err
		}
	}

	return nil
}

// writeSOS writes Start of Scan and scan data
func (enc *Encoder) writeSOS(writer *jpegseg.Writer, pixelData []byte) error {
	// Write SOS header
	data := make([]byte, 1+enc.components*2+3)
	data[0] = byte(enc.components)

	if enc.components == 1 {
		data[1] = 1    // Component ID, as jpeg_set_colorspace assigns it
		data[2] = 0x00 // DC table 0, AC table 0
	} else {
		data[1] = 1    // Y component ID
		data[2] = 0x00 // DC table 0, AC table 0
		data[3] = 2    // Cb component ID
		data[4] = 0x11 // DC table 1, AC table 1
		data[5] = 3    // Cr component ID
		data[6] = 0x11 // DC table 1, AC table 1
	}

	// Spectral selection
	data[1+enc.components*2] = 0  // Start of spectral selection
	data[2+enc.components*2] = 63 // End of spectral selection
	data[3+enc.components*2] = 0  // Successive approximation

	if err := writer.WriteSegment(jpegseg.MarkerSOS, data); err != nil {
		return err
	}

	// Encode scan data
	return enc.encodeScan(writer, pixelData)
}

// computeCoefficients runs the DCT and quantization once per block and keeps
// the result for the Huffman passes.
func (enc *Encoder) computeCoefficients(pixelData []byte) {
	blocksWide := standard.DivCeil(enc.width, 8)
	blocksHigh := standard.DivCeil(enc.height, 8)
	blockCount := blocksWide * blocksHigh

	if enc.components == 1 {
		enc.coefs = acquireCoefs(blockCount*64 + blockCount)
		enc.lastNZ = enc.coefs[blockCount*64:]
		index := 0
		var dcPred [3]int
		dataHeight := len(pixelData) / enc.width
		for blockY := 0; blockY < blocksHigh; blockY++ {
			for blockX := 0; blockX < blocksWide; blockX++ {
				block := enc.coefs[index*64 : index*64+64]
				enc.lastNZ[index] = enc.quantizeBlock(block, pixelData, dataHeight, blockX, blockY, enc.width, 0)
				enc.countBlock(block, 0, &dcPred[0])
				index++
			}
		}
		return
	}

	enc.ycbcr = enc.rgbToYCbCr(pixelData)
	mcuCols := standard.DivCeil(enc.width, 16)
	mcuRows := standard.DivCeil(enc.height, 8)
	yStride := mcuCols * 16
	cStride := mcuCols * 8
	blockCount = mcuCols * mcuRows * 4
	enc.coefs = acquireCoefs(blockCount*64 + blockCount)
	enc.lastNZ = enc.coefs[blockCount*64:]
	index := 0
	var dcPred [3]int
	var lastLumaDC int32
	yHeight := len(enc.ycbcr.Y) / yStride
	cHeight := len(enc.ycbcr.Cb) / cStride
	for mcuY := 0; mcuY < mcuRows; mcuY++ {
		for mcuX := 0; mcuX < mcuCols; mcuX++ {
			// 4:2:2 MCU: two full-resolution luma blocks and one Cb/Cr block.
			for sub := 0; sub < 2; sub++ {
				block := enc.coefs[index*64 : index*64+64]
				if (2*mcuX+sub)*8 >= enc.width {
					// No pixel feeds this block, which happens when the last MCU
					// is narrower than two blocks. The reference emits a block
					// whose DC difference and AC coefficients are all zero.
					clear(block)
					block[0] = lastLumaDC
					enc.lastNZ[index] = 0
				} else {
					enc.lastNZ[index] = enc.quantizeBlock(block, enc.ycbcr.Y, yHeight, 2*mcuX+sub, mcuY, yStride, 0)
					lastLumaDC = block[0]
				}
				enc.countBlock(block, 0, &dcPred[0])
				index++
			}
			block := enc.coefs[index*64 : index*64+64]
			enc.lastNZ[index] = enc.quantizeBlock(block, enc.ycbcr.Cb, cHeight, mcuX, mcuY, cStride, 1)
			enc.countBlock(block, 1, &dcPred[1])
			index++
			block = enc.coefs[index*64 : index*64+64]
			enc.lastNZ[index] = enc.quantizeBlock(block, enc.ycbcr.Cr, cHeight, mcuX, mcuY, cStride, 1)
			enc.countBlock(block, 1, &dcPred[2])
			index++
		}
	}
}

func (enc *Encoder) countBlock(block []int32, tableIdx int, dcPred *int) {
	if enc.optimizeHuffman {
		countCoefficients(&enc.freq, block, tableIdx, dcPred)
	}
}

// useStandardHuffmanTables installs the fixed IJG baseline tables, matching the
// reference encoder's default (it does not enable optimize_coding).
func (enc *Encoder) useStandardHuffmanTables() error {
	if err := enc.installStandardTable(0,
		standard.StandardDCLuminanceBits, standard.StandardDCLuminanceValues,
		standard.StandardACLuminanceBits, standard.StandardACLuminanceValues); err != nil {
		return err
	}
	if enc.components == 3 {
		return enc.installStandardTable(1,
			standard.StandardDCChrominanceBits, standard.StandardDCChrominanceValues,
			standard.StandardACChrominanceBits, standard.StandardACChrominanceValues)
	}
	return nil
}

func (enc *Encoder) installStandardTable(idx int, dcBits [16]int, dcValues []byte, acBits [16]int, acValues []byte) error {
	dcTable := &standard.HuffmanTable{Bits: dcBits, Values: dcValues}
	if err := dcTable.Build(); err != nil {
		return err
	}
	acTable := &standard.HuffmanTable{Bits: acBits, Values: acValues}
	if err := acTable.Build(); err != nil {
		return err
	}
	enc.dcTables[idx] = dcTable
	enc.acTables[idx] = acTable
	enc.dcCodes[idx] = standard.BuildHuffmanCodes(dcTable)
	enc.acCodes[idx] = standard.BuildHuffmanCodes(acTable)
	return nil
}

// encodeScan encodes the scan data
func (enc *Encoder) encodeScan(writer *jpegseg.Writer, _ []byte) error {
	var scanBuf bytes.Buffer
	huffEnc := standard.NewHuffmanEncoder(&scanBuf)

	var dcPred [3]int
	for index := 0; index < len(enc.lastNZ); index++ {
		coef := enc.coefs[index*64 : index*64+64]
		tableIdx, comp := enc.blockTable(index)
		if err := enc.encodeBlock(huffEnc, coef, enc.lastNZ[index], tableIdx, &dcPred[comp]); err != nil {
			return err
		}
	}

	if err := huffEnc.Flush(); err != nil {
		return err
	}

	// Write scan data
	if err := writer.WriteBytes(scanBuf.Bytes()); err != nil {
		return err
	}

	return nil
}

// blockTable returns the Huffman table and DC predictor slot for the block at
// the given position in scan order. Color frames store each 4:2:2 MCU as
// Y, Y, Cb, Cr so the pattern repeats every four blocks.
func (enc *Encoder) blockTable(index int) (table, component int) {
	if enc.components == 1 {
		return 0, 0
	}
	switch index & 3 {
	case 0, 1:
		return 0, 0
	case 2:
		return 1, 1
	default:
		return 1, 2
	}
}

// YCbCrData holds YCbCr image data
type YCbCrData struct {
	Y  []byte
	Cb []byte
	Cr []byte
}

// rgbToYCbCr converts RGB to YCbCr with 4:2:2 chroma subsampling, matching the
// reference encoder's lossy color default. Luma stays at full resolution; each
// chroma sample is the average of its two horizontally adjacent pixels.
func (enc *Encoder) rgbToYCbCr(rgb []byte) *YCbCrData {
	mcuCols := standard.DivCeil(enc.width, 16)
	mcuRows := standard.DivCeil(enc.height, 8)
	yStride := mcuCols * 16
	cStride := mcuCols * 8
	height := mcuRows * 8

	data := acquireYCbCr(yStride*height, cStride*height)
	y, cb, cr := data.Y, data.Cb, data.Cr
	chromaWidth := (enc.width + 1) >> 1

	for row := 0; row < enc.height; row++ {
		src := rgb[row*enc.width*3:]
		yRow := y[row*yStride:]
		cbRow := cb[row*cStride:]
		crRow := cr[row*cStride:]
		col := 0
		for ; col+1 < enc.width; col += 2 {
			r0, g0, b0 := int(src[col*3]), int(src[col*3+1]), int(src[col*3+2])
			r1, g1, b1 := int(src[col*3+3]), int(src[col*3+4]), int(src[col*3+5])
			yRow[col] = byte((19595*r0 + 38470*g0 + 7471*b0 + 32768) >> 16)
			yRow[col+1] = byte((19595*r1 + 38470*g1 + 7471*b1 + 32768) >> 16)
			cb0 := clampSample((-11059*r0 - 21709*g0 + 32768*b0 + 8421375) >> 16)
			cr0 := clampSample((32768*r0 - 27439*g0 - 5329*b0 + 8421375) >> 16)
			cb1 := clampSample((-11059*r1 - 21709*g1 + 32768*b1 + 8421375) >> 16)
			cr1 := clampSample((32768*r1 - 27439*g1 - 5329*b1 + 8421375) >> 16)
			half := col >> 1
			// jcsample.c rounds the 2:1 average with an alternating 0,1 bias so
			// that a fractional half does not always round up.
			bias := half & 1
			cbRow[half] = byte((int(cb0) + int(cb1) + bias) >> 1)
			crRow[half] = byte((int(cr0) + int(cr1) + bias) >> 1)
		}
		if col < enc.width {
			r, g, b := int(src[col*3]), int(src[col*3+1]), int(src[col*3+2])
			yRow[col] = byte((19595*r + 38470*g + 7471*b + 32768) >> 16)
			cbRow[chromaWidth-1] = clampSample((-11059*r - 21709*g + 32768*b + 8421375) >> 16)
			crRow[chromaWidth-1] = clampSample((32768*r - 27439*g - 5329*b + 8421375) >> 16)
		}
		// Replicate the right edge so the padded block has no stripes.
		lastY := yRow[enc.width-1]
		for col := enc.width; col < yStride; col++ {
			yRow[col] = lastY
		}
		lastCb, lastCr := cbRow[chromaWidth-1], crRow[chromaWidth-1]
		for col := chromaWidth; col < cStride; col++ {
			cbRow[col] = lastCb
			crRow[col] = lastCr
		}
	}

	// Replicate the bottom rows.
	if enc.height < height {
		lastY := (enc.height - 1) * yStride
		lastC := (enc.height - 1) * cStride
		for row := enc.height; row < height; row++ {
			copy(y[row*yStride:], y[lastY:lastY+yStride])
			copy(cb[row*cStride:], cb[lastC:lastC+cStride])
			copy(cr[row*cStride:], cr[lastC:lastC+cStride])
		}
	}

	return data
}

// clampSample rounds a clamped 8-bit sample.
func clampSample(v int) byte {
	if v < 0 {
		return 0
	}
	if v > 255 {
		return 255
	}
	return byte(v)
}

// encodeBlock encodes one block of quantized coefficients.
func (enc *Encoder) encodeBlock(huffEnc *standard.HuffmanEncoder, coef []int32, last int32, tableIdx int, dcPred *int) error {
	// Encode DC coefficient
	dcDiff := int(coef[0]) - *dcPred
	*dcPred = int(coef[0])

	cat, bits := huffEnc.EncodeCategory(dcDiff)
	dcCode := enc.dcCodes[tableIdx][cat]
	// The code and its amplitude share one write call; the amplitude never
	// exceeds 11 bits for 8-bit data.
	if err := huffEnc.WriteBits(uint32(dcCode.Code)<<uint(cat&63)|bits, dcCode.Len+cat); err != nil {
		return err
	}

	// Encode AC coefficients
	acCode := enc.acCodes[tableIdx]
	zeroRun := 0

	// Flat blocks stop here: the quantizer already found the last nonzero, so an
	// all-zero tail costs one comparison instead of 63 iterations.
	if last == 0 {
		code := acCode[0x00]
		return huffEnc.WriteBits(uint32(code.Code), code.Len)
	}

	for k := 1; k <= int(last); k++ {
		val := int(coef[k])

		if val == 0 {
			zeroRun++
			continue
		}

		// Emit any pending zero runs
		for zeroRun >= 16 {
			// ZRL: 16 zeros
			code := acCode[0xF0]
			if err := huffEnc.WriteBits(uint32(code.Code), code.Len); err != nil {
				return err
			}
			zeroRun -= 16
		}

		cat, bits := huffEnc.EncodeCategory(val)
		rs := byte((zeroRun << 4) | cat)
		code := acCode[rs]
		if err := huffEnc.WriteBits(uint32(code.Code)<<uint(cat&63)|bits, code.Len+cat); err != nil {
			return err
		}

		zeroRun = 0
	}

	// EOB when the emitted run ends before coefficient 63, or the last raw
	// coefficient quantized to zero.
	if last < 63 || zeroRun > 0 {
		code := acCode[0x00]
		if err := huffEnc.WriteBits(uint32(code.Code), code.Len); err != nil {
			return err
		}
	}

	return nil
}

// prepareQuantTable precomputes the quantization divisor and its reciprocal.
func (enc *Encoder) prepareQuantTable(tableIdx int) {
	// Store the tables in zigzag order: the quantizer and the entropy encoder
	// then walk the coefficients sequentially.
	for k := 0; k < 64; k++ {
		divisor := uint32(enc.qtables[tableIdx][standard.ZigZag[k]] * 8)
		enc.qdivisors[tableIdx][k] = divisor
		// ceil(2^32/divisor): rounding a magnitude by (2x+divisor)*magic>>33
		// equals (x + divisor/2) / divisor exactly for the DCT range.
		enc.qmagic[tableIdx][k] = (uint64(1)<<32 + uint64(divisor) - 1) / uint64(divisor)
	}
}

func (enc *Encoder) quantizeBlock(dst []int32, data []byte, dataHeight, blockX, blockY, stride, tableIdx int) int32 {
	// The DCT reads a strided block in place. Only the right and bottom edges
	// need a copied, clamped block.
	var block [64]byte
	startX := blockX * 8
	startY := blockY * 8
	src := block[:]
	srcStride := 8
	if startY+8 <= dataHeight && startX+8 <= stride {
		src = data[startY*stride+startX:]
		srcStride = stride
	} else {
		for y := 0; y < 8; y++ {
			srcY := min(startY+y, dataHeight-1)
			for x := 0; x < 8; x++ {
				srcX := min(startX+x, stride-1)
				block[y*8+x] = data[srcY*stride+srcX]
			}
		}
	}

	// IJG's integer DCT retains an eightfold scale that its quantizer removes.
	var coef [64]int32
	standard.DCTISlow(src, srcStride, coef[:])

	// Quantize with a reciprocal multiply; the magic number is exact for the
	// 16-bit coefficient range the integer DCT produces.
	if enc.qmagic[tableIdx][0] == 0 {
		enc.prepareQuantTable(tableIdx)
	}
	divisors := &enc.qdivisors[tableIdx]
	magic := &enc.qmagic[tableIdx]
	// Trailing zeros in scan order quantize to zero, so find the last nonzero
	// coefficient first: a flat block then costs one probe per coefficient and
	// no multiplies, while dense blocks pay only a few probes.
	last := 0
	for k := 63; k >= 1; k-- {
		if coef[standard.ZigZag[k]] != 0 {
			last = k
			break
		}
	}
	for k := 0; k <= last; k++ {
		c := coef[standard.ZigZag[k]]
		divisor := divisors[k]
		var magnitude uint32
		if c < 0 {
			magnitude = uint32(-c)
		} else {
			magnitude = uint32(c)
		}
		scaled := 2*uint64(magnitude) + uint64(divisor)
		q := int32((scaled * magic[k]) >> 33)
		if c < 0 {
			q = -q
		}
		dst[k] = q
	}
	if last < 63 {
		clear(dst[last+1:])
	}
	return int32(last)
}

type huffmanFrequencies struct {
	dc [2][256]uint64
	ac [2][256]uint64
}

func (enc *Encoder) optimizeHuffmanTables() {
	frequencies := &enc.freq
	tableCount := 1
	if enc.components == 3 {
		tableCount = 2
	}
	for tableIdx := 0; tableIdx < tableCount; tableIdx++ {
		enc.dcTables[tableIdx] = standard.BuildOptimalHuffmanTable(frequencies.dc[tableIdx])
		enc.acTables[tableIdx] = standard.BuildOptimalHuffmanTable(frequencies.ac[tableIdx])
		enc.dcCodes[tableIdx] = standard.BuildHuffmanCodes(enc.dcTables[tableIdx])
		enc.acCodes[tableIdx] = standard.BuildHuffmanCodes(enc.acTables[tableIdx])
	}
}

func countCoefficients(frequencies *huffmanFrequencies, coef []int32, tableIdx int, dcPred *int) {
	dcDiff := int(coef[0]) - *dcPred
	*dcPred = int(coef[0])
	frequencies.dc[tableIdx][huffmanCategory(dcDiff)]++

	zeroRun := 0
	for k := 1; k < 64; k++ {
		value := int(coef[k])
		if value == 0 {
			zeroRun++
			continue
		}

		for zeroRun >= 16 {
			frequencies.ac[tableIdx][0xF0]++
			zeroRun -= 16
		}
		frequencies.ac[tableIdx][byte((zeroRun<<4)|huffmanCategory(value))]++
		zeroRun = 0
	}
	if zeroRun > 0 {
		frequencies.ac[tableIdx][0]++
	}
}

func huffmanCategory(value int) int {
	if value < 0 {
		value = -value
	}
	return bits.Len(uint(value))
}
