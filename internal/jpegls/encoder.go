package jpegls

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"sync"

	"github.com/cocosip/go-dicom-codecs/internal/jpegls/runmode"
	"github.com/cocosip/go-dicom-codecs/internal/jpegseg"
)

// pixelIntPool reuses the per-frame integer sample buffer across encodes.
var pixelIntPool sync.Pool // stores *[]int

func acquirePixelInts(n int) []int {
	if pooled, ok := pixelIntPool.Get().(*[]int); ok && cap(*pooled) >= n {
		return (*pooled)[:n]
	}
	return make([]int, n)
}

func releasePixelInts(pixels []int) {
	if pixels != nil {
		full := pixels[:cap(pixels)]
		pixelIntPool.Put(&full)
	}
}

// scanBytePool reuses the unstuffed scan copy across decodes. It is as large as
// the compressed frame, so a fresh allocation is a large-object allocation that
// the runtime has to zero before handing out.
var scanBytePool sync.Pool // stores *[]byte

func acquireScanBytes(n int) []byte {
	if pooled, ok := scanBytePool.Get().(*[]byte); ok && cap(*pooled) >= n {
		return (*pooled)[:0]
	}
	return make([]byte, 0, n)
}

func releaseScanBytes(data []byte) {
	if data == nil || cap(data) > 32<<20 {
		return
	}
	full := data[:0]
	scanBytePool.Put(&full)
}

// Encoder represents a JPEG-LS encoder. Near=0 is lossless; Near>0 is
// near-lossless, with Near as the maximum permitted per-sample error.
type Encoder struct {
	width      int
	height     int
	components int
	bitDepth   int
	maxVal     int // Maximum sample value (2^bitDepth - 1)
	near       int // NEAR parameter: 0 = lossless

	traits         Traits
	contextTable   *ContextTable
	quantizer      *GradientQuantizer
	runModeScanner *RunModeScanner // Manages run mode state and operations
}

// NewEncoder creates a new JPEG-LS encoder.
// near is the maximum per-sample error; 0 selects lossless coding.
func NewEncoder(width, height, components, bitDepth, near int) *Encoder {
	maxVal := (1 << uint(bitDepth)) - 1
	traits := NewTraits(maxVal, near, 64)

	return &Encoder{
		width:          width,
		height:         height,
		components:     components,
		bitDepth:       bitDepth,
		maxVal:         maxVal,
		near:           near,
		traits:         traits,
		contextTable:   NewContextTable(maxVal, near, traits.Reset),
		quantizer:      NewGradientQuantizer(traits.T1, traits.T2, traits.T3, traits.Near),
		runModeScanner: NewRunModeScanner(traits),
	}
}

// Encode encodes pixel data to JPEG-LS format with Near=0 (lossless).
// pixelData: raw pixel values (interleaved for multi-component)
// Returns: JPEG-LS compressed data
func Encode(pixelData []byte, width, height, components, bitDepth int) ([]byte, error) {
	return EncodeWithNear(pixelData, width, height, components, bitDepth, 0)
}

// EncodeWithNear encodes pixel data to JPEG-LS format.
// near=0 is lossless; near>0 selects near-lossless coding.
func EncodeWithNear(pixelData []byte, width, height, components, bitDepth, near int) ([]byte, error) {
	if width <= 0 || height <= 0 {
		return nil, jpegseg.ErrInvalidDimensions
	}

	if components != 1 && components != 3 {
		return nil, jpegseg.ErrInvalidComponents
	}

	if bitDepth < 2 || bitDepth > 16 {
		return nil, fmt.Errorf("invalid bit depth: %d (must be 2-16)", bitDepth)
	}

	if near < 0 || near > 255 {
		return nil, fmt.Errorf("invalid NEAR parameter: %d (must be 0-255)", near)
	}

	encoder := NewEncoder(width, height, components, bitDepth, near)
	return encoder.encode(pixelData)
}

// computeErrorValue implements the JPEG-LS reference compute_error_value: narrow to sample precision.
// computeErrorValue delegates to the standard error quantisation, which for
// NEAR=0 reduces to a modulo-range wrap of the sample precision.
func (enc *Encoder) computeErrorValue(delta int) int {
	return enc.traits.ComputeErrorValue(delta)
}

// encode performs the actual encoding
func (enc *Encoder) encode(pixelData []byte) ([]byte, error) {
	var buf bytes.Buffer
	writer := jpegseg.NewWriter(&buf)

	// Write SOI marker
	if err := writer.WriteMarker(jpegseg.MarkerSOI); err != nil {
		return nil, err
	}

	// Write SOF55 marker (JPEG-LS)
	if err := enc.writeSOF55(writer); err != nil {
		return nil, err
	}

	// The JPEG-LS reference encoder writes the preset coding parameters for
	// samples wider than 12 bits; DICOM PS3.5 A.4.3 also requires the
	// interchange format to carry all parameter specifications.
	if enc.bitDepth > 12 {
		if err := enc.writePresetParameters(writer); err != nil {
			return nil, err
		}
	}

	// Write SOS marker
	if err := enc.writeSOS(writer); err != nil {
		return nil, err
	}

	// Encode scan data
	if err := enc.encodeScan(writer, pixelData); err != nil {
		return nil, err
	}

	// Write EOI marker
	if err := writer.WriteMarker(jpegseg.MarkerEOI); err != nil {
		return nil, err
	}

	return buf.Bytes(), nil
}

// writeSOF55 writes Start of Frame marker for JPEG-LS
func (enc *Encoder) writeSOF55(writer *jpegseg.Writer) error {
	// SOF55 = 0xFFF7
	// Data length = 6 (fixed header) + components*3 (component specs)
	// Note: WriteSegment adds the 2-byte length field automatically
	length := 6 + enc.components*3
	data := make([]byte, length)

	data[0] = byte(enc.bitDepth)      // Precision
	data[1] = byte(enc.height >> 8)   // Height MSB
	data[2] = byte(enc.height & 0xFF) // Height LSB
	data[3] = byte(enc.width >> 8)    // Width MSB
	data[4] = byte(enc.width & 0xFF)  // Width LSB
	data[5] = byte(enc.components)    // Number of components

	// Component specifications
	for i := 0; i < enc.components; i++ {
		offset := 6 + i*3
		data[offset] = byte(i + 1) // Component ID
		data[offset+1] = 0x11      // Sampling factors (1x1)
		data[offset+2] = 0         // Quantization table (not used in lossless)
	}

	return writer.WriteSegment(0xFFF7, data)
}

// writePresetParameters writes the LSE preset coding parameters segment.
func (enc *Encoder) writePresetParameters(writer *jpegseg.Writer) error {
	data := make([]byte, 11)
	data[0] = 1 // Preset coding parameters
	binary.BigEndian.PutUint16(data[1:], uint16(enc.traits.MaxVal))
	binary.BigEndian.PutUint16(data[3:], uint16(enc.traits.T1))
	binary.BigEndian.PutUint16(data[5:], uint16(enc.traits.T2))
	binary.BigEndian.PutUint16(data[7:], uint16(enc.traits.T3))
	binary.BigEndian.PutUint16(data[9:], uint16(enc.traits.Reset))
	return writer.WriteSegment(0xFFF8, data)
}

// writeSOS writes Start of Scan marker
func (enc *Encoder) writeSOS(writer *jpegseg.Writer) error {
	length := 4 + enc.components*2
	data := make([]byte, length)

	data[0] = byte(enc.components) // Number of components

	// Component selectors
	for i := 0; i < enc.components; i++ {
		offset := 1 + i*2
		data[offset] = byte(i + 1) // Component ID
		data[offset+1] = 0         // No AC/DC tables in JPEG-LS
	}

	// NEAR parameter: 0 for lossless, >0 for near-lossless.
	data[length-3] = byte(enc.near)

	// DICOM RGB frames are interleaved (RGBRGB...), so emit a sample-interleaved
	// JPEG-LS scan. A multi-component scan with ILV=0 is not a valid substitute.
	if enc.components > 1 {
		data[length-2] = 2
	}

	// Point transform (0)
	data[length-1] = 0

	return writer.WriteSegment(jpegseg.MarkerSOS, data)
}

// encodeScan encodes the scan data
func (enc *Encoder) encodeScan(writer *jpegseg.Writer, pixelData []byte) error {
	// Create Golomb writer for entropy coding
	var scanBuf bytes.Buffer
	scanBuf.Grow(len(pixelData)/2 + 1024)
	gw := NewGolombWriter(&scanBuf)

	// Convert pixel data to integers. The encoder overwrites each sample with
	// its reconstructed value, so the buffer is private and then reused.
	pixels := enc.pixelsToIntegers(pixelData)
	defer releasePixelInts(pixels)

	if enc.components > 1 {
		if err := enc.encodeSampleInterleavedFast(gw, pixels); err != nil {
			return err
		}
	} else {
		// Grayscale has one component and is encoded as a single scan.
		if err := enc.encodeComponentFast(gw, pixels); err != nil {
			return err
		}
	}

	// Flush remaining bits
	if err := gw.Flush(); err != nil {
		return err
	}

	// Write scan data directly (it's already byte-stuffed by GolombWriter)
	_, err := writer.Write(scanBuf.Bytes())
	return err
}

func (enc *Encoder) encodeSampleInterleaved(gw *GolombWriter, pixels []int) error {
	var previousLineFirst, previousPreviousLineFirst [3]int
	for y := 0; y < enc.height; y++ {
		x := 0
		for x < enc.width {
			var ra, rb, rc, rd [3]int
			var qs [3]int
			for comp := 0; comp < enc.components; comp++ {
				ra[comp], rb[comp], rc[comp], rd[comp] = enc.sampleNeighbors(pixels, x, y, comp, previousLineFirst[comp], previousPreviousLineFirst[comp])
				q1, q2, q3 := enc.quantizer.ComputeContext(ra[comp], rb[comp], rc[comp], rd[comp])
				qs[comp] = ComputeContextID(q1, q2, q3)
			}

			if qs[0] == 0 && qs[1] == 0 && qs[2] == 0 {
				processed, err := enc.encodeSampleRunMode(gw, pixels, x, y, previousLineFirst)
				if err != nil {
					return err
				}
				x += processed
				continue
			}

			for comp := 0; comp < enc.components; comp++ {
				if err := enc.encodeRegularSample(gw, pixels, x, y, comp, qs[comp], ra[comp], rb[comp], rc[comp]); err != nil {
					return err
				}
			}
			x++
		}
		for comp := 0; comp < enc.components; comp++ {
			previousPreviousLineFirst[comp] = previousLineFirst[comp]
			previousLineFirst[comp] = pixels[(y*enc.width)*enc.components+comp]
		}
	}

	return nil
}

func (enc *Encoder) encodeRegularSample(gw *GolombWriter, pixels []int, x, y, comp, qs, ra, rb, rc int) error {
	sign := BitwiseSign(qs)
	// qs is already the context ID from ComputeContextID; apply sign symmetry.
	contextIdx := ApplySign(qs, sign)
	if contextIdx < 0 || contextIdx >= len(enc.contextTable.contexts) {
		return fmt.Errorf("context index %d out of bounds [0, %d)", contextIdx, len(enc.contextTable.contexts))
	}
	ctx := &enc.contextTable.contexts[contextIdx]
	k := ctx.ComputeGolombParameter()
	predicted := Predict(ra, rb, rc)
	predictedValue := enc.traits.CorrectPrediction(predicted + ApplySign(int(ctx.C), sign))
	idx := (y*enc.width+x)*enc.components + comp
	errorValue := enc.traits.ComputeErrorValue(ApplySign(pixels[idx]-predictedValue, sign))
	mappedError := MapErrorValue(ctx.GetErrorCorrection(k|enc.near, enc.near) ^ errorValue)
	if err := gw.EncodeMappedValue(k, mappedError, enc.traits.Limit, enc.traits.Qbpp); err != nil {
		return err
	}
	ctx.UpdateContext(errorValue, enc.near, enc.traits.Reset)
	pixels[idx] = enc.traits.ComputeReconstructedSample(predictedValue, ApplySign(errorValue, sign))
	return nil
}

func (enc *Encoder) encodeSampleRunMode(gw *GolombWriter, pixels []int, x, y int, previousLineFirst [3]int) (int, error) {
	comps := enc.components
	rowStart := (y * enc.width) * comps
	near := enc.near

	// The run value is the left neighbour of the first sample, and every run
	// pixel is overwritten with it, so the comparison value stays fixed for the
	// whole run: no neighbour fetch is needed inside the loop.
	var runValue [3]int
	if x == 0 {
		runValue = previousLineFirst
	} else {
		base := rowStart + (x-1)*comps
		for comp := 0; comp < comps; comp++ {
			runValue[comp] = pixels[base+comp]
		}
	}

	// With NEAR=0 a run pixel equals the run value, so writing it back is a
	// no-op and only near-lossless needs the store.
	storeRunPixels := near != 0
	runLength := 0
	if comps == 3 {
		r0, r1, r2 := runValue[0], runValue[1], runValue[2]
		for x+runLength < enc.width {
			idx := rowStart + (x+runLength)*3
			// A run pixel is one whose value is within NEAR of the run value.
			if runmode.Abs(pixels[idx]-r0) > near ||
				runmode.Abs(pixels[idx+1]-r1) > near ||
				runmode.Abs(pixels[idx+2]-r2) > near {
				break
			}
			if storeRunPixels {
				pixels[idx], pixels[idx+1], pixels[idx+2] = r0, r1, r2
			}
			runLength++
		}
	} else {
		for x+runLength < enc.width {
			idx := rowStart + (x+runLength)*comps
			isRunPixel := true
			for comp := 0; comp < comps; comp++ {
				if runmode.Abs(pixels[idx+comp]-runValue[comp]) > near {
					isRunPixel = false
					break
				}
			}
			if !isRunPixel {
				break
			}
			if storeRunPixels {
				for comp := 0; comp < comps; comp++ {
					pixels[idx+comp] = runValue[comp]
				}
			}
			runLength++
		}
	}
	return enc.finishSampleRun(gw, pixels, x, y, runLength, previousLineFirst, runValue)
}

func (enc *Encoder) finishSampleRun(gw *GolombWriter, pixels []int, x, y, runLength int, previousLineFirst, runValue [3]int) (int, error) {
	remaining := enc.width - x
	endOfLine := runLength == remaining
	if err := enc.runModeScanner.EncodeRunLength(gw, runLength, endOfLine); err != nil {
		return 0, err
	}
	if endOfLine {
		return runLength, nil
	}

	comps := enc.components
	pos := x + runLength
	idx := ((y * enc.width) + pos) * comps
	// The interruption sample sits right after the run, so its left neighbour is
	// the run value; only the sample above still has to be fetched.
	var aboveRow int
	if y > 0 {
		aboveRow = (y-1)*enc.width*comps + comps
	}
	for comp := 0; comp < enc.components; comp++ {
		left := runValue[comp]
		above := 0
		if y > 0 {
			if pos == 0 {
				above = previousLineFirst[comp]
			} else {
				above = pixels[aboveRow+(pos-1)*comps+comp]
			}
		}
		xSample := pixels[idx+comp]
		sign := signInt(above - left)
		errorValue := enc.computeErrorValue(sign * (xSample - above))
		if err := enc.runModeScanner.EncodeRunInterruption(gw, enc.runModeScanner.RunModeContexts[0], errorValue); err != nil {
			return 0, err
		}
		pixels[idx+comp] = enc.traits.ComputeReconstructedSample(above, errorValue*sign)
	}
	enc.runModeScanner.DecRunIndex()
	return runLength + 1, nil
}

func (enc *Encoder) sampleNeighbors(pixels []int, x, y, comp, previousLineFirst, previousPreviousLineFirst int) (left, above, aboveLeft, aboveRight int) {
	if x == 0 {
		left = previousLineFirst
		if y > 0 {
			above = previousLineFirst
		}
		aboveLeft = previousPreviousLineFirst
		if y > 0 && enc.width > 1 {
			aboveRight = pixels[((y-1)*enc.width+1)*enc.components+comp]
		} else {
			aboveRight = above
		}
		return
	}

	above = 0
	if y > 0 {
		above = pixels[((y-1)*enc.width+x)*enc.components+comp]
	}
	left = pixels[(y*enc.width+x-1)*enc.components+comp]
	aboveLeft = 0
	if y > 0 {
		aboveLeft = pixels[((y-1)*enc.width+x-1)*enc.components+comp]
		aboveRight = pixels[((y-1)*enc.width+min(x+1, enc.width-1))*enc.components+comp]
	} else {
		aboveRight = above
	}
	return
}

// encodeComponent encodes a single component
// This matches the JPEG-LS reference do_line encoding logic with RUN mode support
func (enc *Encoder) encodeComponent(gw *GolombWriter, pixels []int, comp int) error {
	stride := enc.components
	offset := comp

	// Track edge state to mimic the JPEG-LS reference current_line[-1]/previous_line[-1].
	prevFirstPrev := 0 // first pixel of previous line (y-1), or 0 when y=0
	prevNeg1 := 0      // stored value for rc when x=0: line (y-2) first pixel, or 0

	// Process line by line
	for y := 0; y < enc.height; y++ {
		// Reset run index at start of each line (JPEG-LS standard)
		enc.runModeScanner.ResetLine()

		x := 0
		for x < enc.width {
			idx := (y*enc.width+x)*stride + offset
			if idx >= len(pixels) {
				x++
				continue
			}

			xSample := pixels[idx] // Current sample value

			// Get neighboring pixels (ra=left, rb=top, rc=top-left, rd=top-right)
			var ra, rb, rc, rd int
			if x == 0 {
				// the JPEG-LS reference: current_line[-1] = previous_line[0]; previous_line[-1] carries line-2 first pixel.
				ra = prevFirstPrev
				rb = 0
				if y > 0 {
					rb = prevFirstPrev
				}
				rc = prevNeg1
				if y > 0 && enc.width > 1 {
					rdIdx := ((y-1)*enc.width+(x+1))*stride + offset
					if rdIdx < len(pixels) {
						rd = pixels[rdIdx]
					} else {
						rd = rb
					}
				} else {
					rd = rb
				}
			} else {
				ra, rb, rc, rd = enc.getNeighbors(pixels, x, y, comp)
			}

			// Compute prediction using MED predictor
			predicted := Predict(ra, rb, rc)

			// Compute context ID
			q1, q2, q3 := enc.quantizer.ComputeContext(ra, rb, rc, rd)
			qs := ComputeContextID(q1, q2, q3)

			// Check if we should use RUN mode (qs == 0 means flat region)
			if qs != 0 {
				// Regular mode - matches the JPEG-LS reference do_regular
				sign := BitwiseSign(qs)
				// Resolve from the quantized gradients; GetContext applies the sign
				// symmetry itself and clamps out-of-range IDs.
				ctx := enc.contextTable.GetContext(q1, q2, q3)

				// Get Golomb parameter
				k := ctx.ComputeGolombParameter()

				// Apply prediction correction (the JPEG-LS reference: traits_.correct_prediction(predicted + apply_sign(context.c(), sign)))
				correctionC := ApplySign(int(ctx.C), sign)
				predictedValue := enc.traits.CorrectPrediction(predicted + correctionC)

				// Compute error value (the JPEG-LS reference: traits_.compute_error_value(apply_sign(x - predicted_value, sign)))
				// CRITICAL: Sign must be applied BEFORE modulo/wrapping, not after!
				rawErr := xSample - predictedValue
				signedErr := ApplySign(rawErr, sign)
				errorValue := enc.computeErrorValue(signedErr)

				// Apply error correction and map (the JPEG-LS reference: map_error_value(context.get_error_correction(k | NEAR) ^ error_value))
				errorCorrection := ctx.GetErrorCorrection(k|enc.near, enc.near)
				correctedError := errorCorrection ^ errorValue
				mappedError := MapErrorValue(correctedError)

				// In REGULAR MODE, use limit directly (J[RunIndex] is only for RUN MODE)
				// Encode mapped error
				if err := gw.EncodeMappedValue(k, mappedError, enc.traits.Limit, enc.traits.Qbpp); err != nil {
					return err
				}

				// Update context
				ctx.UpdateContext(errorValue, enc.near, enc.traits.Reset)

				// Store the reconstructed value so later predictions see what the
				// decoder will see. With NEAR>0 this differs from the source sample.
				pixels[idx] = enc.traits.ComputeReconstructedSample(predictedValue, ApplySign(errorValue, sign))

				x++
			} else {
				// RUN mode (qs == 0, flat region)
				pixelsProcessed, err := enc.doRunMode(gw, pixels, x, y, comp, ra)
				if err != nil {
					return err
				}
				x += pixelsProcessed
			}
		}

		// Update edge state for next line
		firstIdx := (y*enc.width+0)*stride + offset
		if firstIdx < len(pixels) {
			nextFirst := pixels[firstIdx]
			prevNeg1 = prevFirstPrev
			prevFirstPrev = nextFirst
		}
	}

	return nil
}

// encodeRunInterruptionPixel encodes the pixel that interrupts a run (the JPEG-LS reference: encode_run_interruption_pixel)
func (enc *Encoder) encodeRunInterruptionPixel(gw *GolombWriter, x, ra, rb int) (int, error) {
	if runmode.Abs(ra-rb) <= enc.traits.Near {
		// Use run mode context 1
		errorValue := enc.computeErrorValue(x - ra)
		if err := enc.runModeScanner.EncodeRunInterruption(gw, enc.runModeScanner.RunModeContexts[1], errorValue); err != nil {
			return 0, err
		}
		return enc.traits.ComputeReconstructedSample(ra, errorValue), nil
	}
	// Use run mode context 0
	errorValue := enc.computeErrorValue((x - rb) * signInt(rb-ra))
	if err := enc.runModeScanner.EncodeRunInterruption(gw, enc.runModeScanner.RunModeContexts[0], errorValue); err != nil {
		return 0, err
	}
	return enc.traits.ComputeReconstructedSample(rb, errorValue*signInt(rb-ra)), nil
}

// doRunMode handles encoding in run mode (when qs == 0)
// This matches the JPEG-LS reference do_run_mode for encoder
func (enc *Encoder) doRunMode(gw *GolombWriter, pixels []int, x, y, comp int, ra int) (int, error) {
	stride := enc.components
	offset := comp

	startIdx := y*enc.width + x
	remainingInLine := enc.width - x

	// Count run length - the JPEG-LS reference: while (traits_.is_near(type_cur_x[run_length], ra))
	runLength := 0
	for runLength < remainingInLine {
		currIdx := (startIdx+runLength)*stride + offset
		if currIdx >= len(pixels) {
			break
		}

		currPixel := pixels[currIdx]

		// is_near: a run pixel is within NEAR of ra. NEAR=0 means exact equality.
		if runmode.Abs(currPixel-ra) > enc.near {
			break
		}

		// Set pixel to ra (for reconstruction)
		pixels[currIdx] = ra
		runLength++
	}

	// Encode run length using RunModeScanner - the JPEG-LS reference: encode_run_pixels(run_length, run_length == count_type_remain)
	endOfLine := (runLength == remainingInLine)
	if err := enc.runModeScanner.EncodeRunLength(gw, runLength, endOfLine); err != nil {
		return 0, err
	}

	if endOfLine {
		return runLength, nil
	}

	// Handle run interruption - the JPEG-LS reference: type_cur_x[run_length] = encode_run_interruption_pixel(...)
	interruptIdx := (startIdx+runLength)*stride + offset
	xInterrupt := pixels[interruptIdx]

	// Get rb (top pixel at interruption point)
	rbIdx := ((y-1)*enc.width+(x+runLength))*stride + offset
	rb := 0
	if rbIdx >= 0 && rbIdx < len(pixels) {
		rb = pixels[rbIdx]
	}

	// Encode interruption pixel
	reconstructed, err := enc.encodeRunInterruptionPixel(gw, xInterrupt, ra, rb)
	if err != nil {
		return 0, err
	}

	// Store reconstructed value
	pixels[interruptIdx] = reconstructed

	// Decrement run index - the JPEG-LS reference: decrement_run_index()
	enc.runModeScanner.DecRunIndex()

	return runLength + 1, nil
}

// getNeighbors gets the neighboring pixels for prediction
// Returns: a (left), b (top), c (top-left), d (top-right)
func (enc *Encoder) getNeighbors(pixels []int, x, y, comp int) (int, int, int, int) {
	stride := enc.components
	offset := comp

	// Default values for edges
	a, b, c, d := 0, 0, 0, 0

	// a = left pixel (West)
	// the JPEG-LS reference: current_line_[-1] is initialized to previous_line_[0] for first pixel of row
	if x > 0 {
		idx := (y*enc.width+(x-1))*stride + offset
		if idx < len(pixels) {
			a = pixels[idx]
		}
	} else if y > 0 {
		// Special case: x=0, y>0 - the JPEG-LS reference uses previous_line_[0] as current_line_[-1]
		idx := ((y-1)*enc.width+0)*stride + offset
		if idx < len(pixels) {
			a = pixels[idx]
		}
	}

	// b = top pixel (North)
	if y > 0 {
		idx := ((y-1)*enc.width+x)*stride + offset
		if idx < len(pixels) {
			b = pixels[idx]
		}
	}

	// c = top-left pixel (North-West)
	// the JPEG-LS reference: when x=0, rc = previous_line_[-1], which gets updated at END of each row to current_line_[0]
	// So for row y at x=0: previous_line_[-1] = current_line_[0] from row y-1 = pixels[y-1, 0]
	if x > 0 && y > 0 {
		idx := ((y-1)*enc.width+(x-1))*stride + offset
		if idx < len(pixels) {
			c = pixels[idx]
		}
	} else if x == 0 && y > 0 {
		// Special case: x=0, y>0 - the JPEG-LS reference uses previous_line_[-1] which is kept at 0
		c = 0
	}

	// d = top-right pixel (North-East)
	// the JPEG-LS reference: previous_line_[width_] = previous_line_[width_ - 1]
	if y > 0 {
		if x < enc.width-1 {
			idx := ((y-1)*enc.width+(x+1))*stride + offset
			if idx < len(pixels) {
				d = pixels[idx]
			}
		} else {
			// Right edge: d = b (rightmost top pixel)
			d = b
		}
	}

	return a, b, c, d
}

// pixelsToIntegers converts pixel bytes to integer array
// JPEG-LS operates on unsigned values in the range [0, MAXVAL]
// For signed data, we must first convert to unsigned by adding an offset
func (enc *Encoder) pixelsToIntegers(pixelData []byte) []int {
	if enc.bitDepth <= 8 {
		// 8-bit or less: one byte per sample
		pixels := acquirePixelInts(len(pixelData))
		for i, b := range pixelData {
			pixels[i] = int(b)
		}
		return pixels
	}

	// 9-16 bit: two bytes per sample (little-endian)
	// Read as int16 to properly handle signed data, then convert to unsigned range
	numPixels := len(pixelData) / 2
	pixels := acquirePixelInts(numPixels)
	for i := 0; i < numPixels; i++ {
		idx := i * 2
		// Read as little-endian uint16 first
		val := uint16(pixelData[idx]) | (uint16(pixelData[idx+1]) << 8)

		// JPEG-LS uses unsigned values [0, MAXVAL]
		// The data is already in the correct unsigned representation
		// (signed values are stored in two's complement, which maps correctly to unsigned range)
		pixels[i] = int(val)
	}
	return pixels
}
