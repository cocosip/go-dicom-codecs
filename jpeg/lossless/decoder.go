package lossless

import (
	"encoding/binary"
	"fmt"

	"github.com/cocosip/go-dicom-codecs/internal/jpegseg"
	"github.com/cocosip/go-dicom-codecs/jpeg/standard"
)

// Decoder represents a JPEG Lossless decoder
type Decoder struct {
	width      int
	height     int
	components int
	precision  int // Bit depth (2-16)
	predictor  int // Predictor selection (1-7)

	dcTables         [2]*standard.HuffmanTable
	dcTableSelectors [3]int
}

// Decode decodes JPEG Lossless data
func Decode(jpegData []byte) (pixelData []byte, width, height, components, bitDepth int, err error) {
	reader := jpegseg.NewReader(jpegData)

	decoder := &Decoder{}

	// Read SOI marker
	marker, err := reader.ReadMarker()
	if err != nil {
		return nil, 0, 0, 0, 0, err
	}
	if marker != jpegseg.MarkerSOI {
		return nil, 0, 0, 0, 0, jpegseg.ErrInvalidSOI
	}

	// Parse JPEG segments
	for {
		marker, err := reader.ReadMarker()
		if err != nil {
			return nil, 0, 0, 0, 0, err
		}

		switch marker {
		case jpegseg.MarkerSOF3:
			if err := decoder.parseSOF3(reader); err != nil {
				return nil, 0, 0, 0, 0, err
			}

		case jpegseg.MarkerDHT:
			if err := decoder.parseDHT(reader); err != nil {
				return nil, 0, 0, 0, 0, err
			}

		case jpegseg.MarkerSOS:
			if err := decoder.parseSOS(reader); err != nil {
				return nil, 0, 0, 0, 0, err
			}

			// Decode scan data
			pixelData, err := decoder.decodeScan(reader)
			if err != nil {
				return nil, 0, 0, 0, 0, err
			}

			return pixelData, decoder.width, decoder.height, decoder.components, decoder.precision, nil

		case jpegseg.MarkerEOI:
			return nil, 0, 0, 0, 0, fmt.Errorf("unexpected EOI before scan data")

		default:
			// Skip unknown markers
			if jpegseg.HasLength(marker) {
				_, err := reader.ReadSegment()
				if err != nil {
					return nil, 0, 0, 0, 0, err
				}
			}
		}
	}
}

// parseSOF3 parses Start of Frame (Lossless)
func (d *Decoder) parseSOF3(reader *jpegseg.Reader) error {
	data, err := reader.ReadSegment()
	if err != nil {
		return err
	}

	if len(data) < 6 {
		return jpegseg.ErrInvalidSOF
	}

	d.precision = int(data[0])
	if d.precision < 2 || d.precision > 16 {
		return fmt.Errorf("invalid precision: %d (must be 2-16)", d.precision)
	}

	d.height = int(data[1])<<8 | int(data[2])
	d.width = int(data[3])<<8 | int(data[4])
	d.components = int(data[5])

	if d.width <= 0 || d.height <= 0 {
		return jpegseg.ErrInvalidDimensions
	}

	if d.components != 1 && d.components != 3 {
		return jpegseg.ErrInvalidComponents
	}

	return nil
}

// parseDHT parses Define Huffman Table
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
		offset++

		tc := (tcTh >> 4) & 0x0F // Table class (0 = DC)
		th := tcTh & 0x0F        // Table ID

		if th >= 2 {
			return fmt.Errorf("invalid Huffman table ID: %d", th)
		}

		// Read bit counts
		var bits [16]int
		totalSymbols := 0
		for i := 0; i < 16; i++ {
			if offset >= len(data) {
				return jpegseg.ErrInvalidDHT
			}
			bits[i] = int(data[offset])
			totalSymbols += bits[i]
			offset++
		}

		// Read symbol values
		if offset+totalSymbols > len(data) {
			return jpegseg.ErrInvalidDHT
		}
		values := make([]byte, totalSymbols)
		copy(values, data[offset:offset+totalSymbols])
		offset += totalSymbols

		// Build Huffman table
		var bitsArray [16]int
		copy(bitsArray[:], bits[:])
		table := standard.BuildStandardHuffmanTable(bitsArray, values)

		if tc == 0 {
			// DC table (used for lossless)
			d.dcTables[th] = table
		}
	}

	return nil
}

// parseSOS parses Start of Scan
func (d *Decoder) parseSOS(reader *jpegseg.Reader) error {
	data, err := reader.ReadSegment()
	if err != nil {
		return err
	}

	if len(data) < 1+d.components*2+3 {
		return jpegseg.ErrInvalidSOS
	}

	numComponents := int(data[0])
	if numComponents != d.components {
		return fmt.Errorf("SOS component count %d does not match SOF %d", numComponents, d.components)
	}

	// Parse spectral selection (contains predictor)
	d.predictor = int(data[1+d.components*2]) // Ss field contains predictor

	if d.predictor < 1 || d.predictor > 7 {
		return fmt.Errorf("invalid predictor: %d (must be 1-7)", d.predictor)
	}

	for component := 0; component < d.components; component++ {
		selector := int(data[2+component*2] >> 4)
		if selector >= len(d.dcTables) {
			return fmt.Errorf("invalid DC Huffman table selector: %d", selector)
		}
		d.dcTableSelectors[component] = selector
	}

	return nil
}

// decodeScan decodes the scan data straight into interleaved pixel bytes.
func (d *Decoder) decodeScan(reader *jpegseg.Reader) ([]byte, error) {
	var tables [3]*standard.HuffmanTable
	for i := 0; i < d.components; i++ {
		tables[i] = d.dcTables[d.dcTableSelectors[i]]
		if tables[i] == nil {
			return nil, fmt.Errorf("huffman table %d not defined", d.dcTableSelectors[i])
		}
	}
	return DecodeScan(reader, d.width, d.height, d.components, d.precision, d.predictor, tables)
}

// DecodeScan reconstructs one lossless scan into interleaved pixel bytes.
func DecodeScan(reader *jpegseg.Reader, width, height, components, precision, predictor int, tables [3]*standard.HuffmanTable) ([]byte, error) {
	// The entropy segment is a read-only view of the input; the Huffman decoder
	// never mutates it, so a private copy would only cost a memmove.
	huffDec := standard.NewHuffmanDecoder(reader.ReadEntropySegment())

	comps := components
	bytesPerSample := (precision + 7) / 8
	modulus := 1 << uint(precision)
	defaultVal := modulus >> 1
	pixelData := make([]byte, width*height*comps*bytesPerSample)

	// Only the current and previous sample rows are needed for prediction.
	// Samples of all components are kept in one flat row buffer.
	prev := make([]int32, comps*width)
	cur := make([]int32, comps*width)
	// Seed the leftmost samples of the first row at midrange.
	for i := range comps {
		prev[i] = int32(defaultVal)
	}

	rowSamples := width * comps
	rowStride := rowSamples * bytesPerSample
	// One row of differences stays in cache between the two passes.
	diffs := make([]int32, rowSamples)
	lossless := standard.NewLosslessDecoder(huffDec, tables, comps)
	// The first row always uses horizontal prediction.
	rowPredictor := 1
	for row := 0; row < height; row++ {
		if err := lossless.Decode(diffs); err != nil {
			return nil, err
		}
		reconstructRow(pixelData[row*rowStride:row*rowStride+rowStride], diffs,
			prev, cur, comps, rowPredictor, modulus, bytesPerSample)
		rowPredictor = predictor
		prev, cur = cur, prev
	}

	return pixelData, nil
}

// reconstructRow applies the predictor to one row of differences.
func reconstructRow(out []byte, diffs []int32, prev, cur []int32, comps, predictor, modulus, bytesPerSample int) {
	rowSamples := len(diffs)
	mask := int32(modulus - 1)
	switch {
	case predictor == 1 && bytesPerSample == 1:
		// Predictor 1 (Ra) is the common case: every sample but the first of a
		// row predicts from its left neighbour.
		for index := 0; index < comps; index++ {
			sample := (prev[index] + diffs[index]) & mask
			cur[index] = sample
			out[index] = byte(sample)
		}
		for index := comps; index < rowSamples; index++ {
			sample := (cur[index-comps] + diffs[index]) & mask
			cur[index] = sample
			out[index] = byte(sample)
		}
	case predictor == 1:
		for index := 0; index < comps; index++ {
			sample := (prev[index] + diffs[index]) & mask
			cur[index] = sample
			binary.LittleEndian.PutUint16(out[index*2:], uint16(sample))
		}
		for index := comps; index < rowSamples; index++ {
			sample := (cur[index-comps] + diffs[index]) & mask
			cur[index] = sample
			binary.LittleEndian.PutUint16(out[index*2:], uint16(sample))
		}
	default:
		switch predictor {
		case 2:
			// Predictor 2 (Rb): every sample predicts from the row above.
			for index := 0; index < rowSamples; index++ {
				sample := (prev[index] + diffs[index]) & mask
				cur[index] = sample
				if bytesPerSample == 1 {
					out[index] = byte(sample)
				} else {
					binary.LittleEndian.PutUint16(out[index*2:], uint16(sample))
				}
			}
			return
		case 3:
			// Predictor 3 (Rc): above-left, except the first sample of a row.
			for index := 0; index < comps; index++ {
				sample := (prev[index] + diffs[index]) & mask
				cur[index] = sample
				if bytesPerSample == 1 {
					out[index] = byte(sample)
				} else {
					binary.LittleEndian.PutUint16(out[index*2:], uint16(sample))
				}
			}
			for index := comps; index < rowSamples; index++ {
				sample := (prev[index-comps] + diffs[index]) & mask
				cur[index] = sample
				if bytesPerSample == 1 {
					out[index] = byte(sample)
				} else {
					binary.LittleEndian.PutUint16(out[index*2:], uint16(sample))
				}
			}
			return
		}
		for index := 0; index < rowSamples; index++ {
			above := int(prev[index])
			predicted := above
			if index >= comps {
				left := int(cur[index-comps])
				aboveLeft := int(prev[index-comps])
				predicted = Predictor(predictor, left, above, aboveLeft)
			}
			sample := int32(predicted+int(diffs[index])) & mask
			cur[index] = sample
			if bytesPerSample == 1 {
				out[index] = byte(sample)
			} else {
				binary.LittleEndian.PutUint16(out[index*2:], uint16(sample))
			}
		}
	}
}
