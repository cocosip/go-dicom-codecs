package lossless

import (
	"bytes"

	"github.com/cocosip/go-dicom-codecs/jpeg/standard"
	"github.com/cocosip/go-dicom-codecs/internal/jpegseg"
)

// Encoder represents a JPEG Lossless encoder (supporting all 7 predictors)
type Encoder struct {
	width      int
	height     int
	components int
	precision  int // Bit depth (2-16)
	predictor  int // Predictor selection (1-7)

	dcTables [2]*standard.HuffmanTable
	dcCodes  [2][]standard.HuffmanCode
}

// Encode encodes pixel data to JPEG Lossless format
// predictor: 0 for auto-select, 1-7 for specific predictor
// bitDepth: 2-16 bits per sample
func Encode(pixelData []byte, width, height, components, bitDepth, predictor int) ([]byte, error) {
	if width <= 0 || height <= 0 {
		return nil, jpegseg.ErrInvalidDimensions
	}

	if components != 1 && components != 3 {
		return nil, jpegseg.ErrInvalidComponents
	}

	if bitDepth < 2 || bitDepth > 16 {
		return nil, jpegseg.ErrInvalidBitDepth
	}

	if predictor < 0 || predictor > 7 {
		return nil, jpegseg.ErrInvalidPredictor
	}

	bytesPerSample := (bitDepth + 7) / 8
	expectedSize := width * height * components * bytesPerSample
	if len(pixelData) < expectedSize {
		return nil, jpegseg.ErrBufferTooSmall
	}

	enc := &Encoder{
		width:      width,
		height:     height,
		components: components,
		precision:  bitDepth,
		predictor:  predictor,
	}

	// Auto-select best predictor if predictor == 0
	if enc.predictor == 0 {
		samples := enc.pixelsToSamples(pixelData)
		enc.predictor = SelectBestPredictor(samples, width, height)
	}

	// The prediction differences are computed once and reused for both the
	// Huffman statistics pass and the entropy pass.
	diffs, frequencies := enc.computeDiffs(pixelData)
	enc.dcTables[0] = standard.BuildOptimalHuffmanTable(frequencies)
	enc.dcCodes[0] = standard.BuildHuffmanCodes(enc.dcTables[0])

	var buf bytes.Buffer
	writer := jpegseg.NewWriter(&buf)

	// Write SOI
	if err := writer.WriteMarker(jpegseg.MarkerSOI); err != nil {
		return nil, err
	}
	// JFIF would identify a three-component lossless frame as YCbCr, so the
	// three-component case carries the Adobe marker that names the transform.
	if components == 1 {
		if err := writer.WriteJFIFAPP0(); err != nil {
			return nil, err
		}
	} else if err := writer.WriteAdobeAPP14(); err != nil {
		return nil, err
	}

	// Write SOF3 (Lossless)
	if err := enc.writeSOF3(writer); err != nil {
		return nil, err
	}

	// Write DHT
	if err := enc.writeDHT(writer); err != nil {
		return nil, err
	}

	// Write SOS and scan data
	if err := enc.writeSOS(writer, diffs, frequencies); err != nil {
		return nil, err
	}

	// Write EOI
	if err := writer.WriteMarker(jpegseg.MarkerEOI); err != nil {
		return nil, err
	}

	return buf.Bytes(), nil
}

// componentID returns the component identifier JPEG reference writes for the frame:
// the ASCII colour letter for a three-component frame, otherwise one.
func (enc *Encoder) componentID(index int) byte {
	if enc.components == 1 {
		return 1
	}
	return "RGB"[index]
}

// writeSOF3 writes Start of Frame (Lossless)
func (enc *Encoder) writeSOF3(writer *jpegseg.Writer) error {
	data := make([]byte, 6+enc.components*3)

	data[0] = byte(enc.precision)   // Precision
	data[1] = byte(enc.height >> 8) // Height high byte
	data[2] = byte(enc.height)      // Height low byte
	data[3] = byte(enc.width >> 8)  // Width high byte
	data[4] = byte(enc.width)       // Width low byte
	data[5] = byte(enc.components)  // Number of components

	if enc.components == 1 {
		// Grayscale
		data[6] = 1    // Component ID
		data[7] = 0x11 // Sampling factors: 1x1
		data[8] = 0    // Tq (not used in lossless, set to 0)
	} else {
		// YCbCr or RGB (no subsampling in lossless)
		for i := 0; i < enc.components; i++ {
			offset := 6 + i*3
			data[offset] = enc.componentID(i)
			data[offset+1] = 0x11      // Sampling factors: 1x1
			data[offset+2] = 0         // Tq (not used)
		}
	}

	return writer.WriteSegment(jpegseg.MarkerSOF3, data)
}

// writeDHT writes Define Huffman Table segments
func (enc *Encoder) writeDHT(writer *jpegseg.Writer) error {
	for i := 0; i < 1; i++ {
		table := enc.dcTables[i]
		totalValues := 0
		for _, count := range table.Bits {
			totalValues += count
		}

		data := make([]byte, 1+16+totalValues)
		data[0] = byte(i) // Table class 0 (DC/Lossless), ID i

		for j := 0; j < 16; j++ {
			data[1+j] = byte(table.Bits[j])
		}

		copy(data[17:], table.Values)

		if err := writer.WriteSegment(jpegseg.MarkerDHT, data); err != nil {
			return err
		}
	}

	return nil
}

// writeSOS writes Start of Scan and scan data
func (enc *Encoder) writeSOS(writer *jpegseg.Writer, diffs []int16, frequencies [256]uint64) error {
	// Write SOS header
	data := make([]byte, 1+enc.components*2+3)
	data[0] = byte(enc.components)

	if enc.components == 1 {
		data[1] = 1    // Component ID
		data[2] = 0x00 // Table selector 0
	} else {
		for i := 0; i < enc.components; i++ {
			data[1+i*2] = enc.componentID(i)
			data[2+i*2] = 0x00        // Native RGB uses the shared DC table 0.
		}
	}

	// Spectral selection
	data[1+enc.components*2] = byte(enc.predictor) // Ss: Predictor selection value (1-7)
	data[2+enc.components*2] = 0                   // Se: not used
	data[3+enc.components*2] = 0                   // Ah/Al: not used

	if err := writer.WriteSegment(jpegseg.MarkerSOS, data); err != nil {
		return err
	}

	// Encode scan data
	return enc.encodeScan(writer, diffs, frequencies)
}

func losslessDifference(sample, predicted int) int {
	return sample - predicted
}

// pixelsToSamples converts byte array to sample arrays
func (enc *Encoder) pixelsToSamples(pixelData []byte) [][]int {
	samples := make([][]int, enc.components)
	for i := range samples {
		samples[i] = make([]int, enc.width*enc.height)
	}

	if enc.precision <= 8 {
		// 8-bit or less: one byte per sample
		for y := 0; y < enc.height; y++ {
			for x := 0; x < enc.width; x++ {
				for i := 0; i < enc.components; i++ {
					val := int(pixelData[(y*enc.width+x)*enc.components+i])
					samples[i][y*enc.width+x] = val
				}
			}
		}
	} else {
		// 9-16 bit: two bytes per sample (little-endian)
		offset := 0
		for y := 0; y < enc.height; y++ {
			for x := 0; x < enc.width; x++ {
				for i := 0; i < enc.components; i++ {
					val := int(pixelData[offset]) | (int(pixelData[offset+1]) << 8)
					samples[i][y*enc.width+x] = val
					offset += 2
				}
			}
		}
	}

	return samples
}
