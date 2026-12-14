package jpegls

import (
	"encoding/binary"
	"fmt"
	"math/bits"
)

// readUnaryFast consumes a unary code (zero bits followed by a one) using the
// 64-bit cache directly; the reference path reads one bit per call.
func (gr *GolombReader) readUnaryFast() (int, error) {
	count := 0
	for {
		if gr.validBits > 0 {
			zeros := bits.LeadingZeros64(gr.readCache)
			if zeros < int(gr.validBits) {
				shift := uint(zeros + 1)
				gr.readCache <<= shift
				gr.validBits -= int32(shift)
				gr.bitsRead += int64(shift)
				return count + zeros, nil
			}
			// Every cached bit is zero: consume them and refill.
			count += int(gr.validBits)
			gr.bitsRead += int64(gr.validBits)
			gr.validBits = 0
			gr.readCache = 0
		}
		if err := gr.fillReadCache(); err != nil {
			return 0, err
		}
	}
}

// decodeValueFast is DecodeValue with the unary prefix read in one step.
func (gr *GolombReader) decodeValueFast(k, limit, quantizedBitsPerPixel int) (int, error) {
	highBits, err := gr.readUnaryFast()
	if err != nil {
		return 0, err
	}
	if highBits >= limit-(quantizedBitsPerPixel+1) {
		val, err := gr.ReadBits(quantizedBitsPerPixel)
		if err != nil {
			return 0, err
		}
		return int(val) + 1, nil
	}
	if k == 0 {
		return highBits, nil
	}
	// Fast path: the remainder is usually already in the cache.
	if gr.validBits >= int32(k) {
		remainder := uint32(gr.readCache >> uint(cacheTBitCount-k))
		gr.readCache <<= uint(k)
		gr.validBits -= int32(k)
		gr.bitsRead += int64(k)
		return (highBits << uint(k)) + int(remainder), nil
	}
	remainder, err := gr.ReadBits(k)
	if err != nil {
		return 0, err
	}
	return (highBits << uint(k)) + int(remainder), nil
}

// gradientTable builds the gradient-quantization lookup used by the fast
// decode loops: d ranges over [-maxVal, maxVal].
// decodeComponentFast decodes a single-component scan straight into output
// bytes; bytesPerSample selects the sample width.
func (dec *Decoder) decodeComponentFast(gr *GolombReader, out []byte, bytesPerSample int) error {
	width, height := dec.width, dec.height
	if dec.components != 1 || len(out) < width*height*bytesPerSample {
		pixels := acquirePixelInts(width * height)
		defer releasePixelInts(pixels)
		if err := dec.decodeComponent(gr, pixels, 0); err != nil {
			return err
		}
		writePixelsToBytes(out, pixels, dec.maxVal, bytesPerSample)
		return nil
	}

	gradTable := acquireGradientTable(dec.traits.MaxVal, dec.near, dec.traits.T1, dec.traits.T2, dec.traits.T3)
	defer releaseGradientTable(gradTable)
	grad := gradTable[:]
	cur := make([]int, width+8)
	prev := make([]int, width+8)
	prevNeg1 := 0
	for y := 0; y < height; y++ {
		if err := dec.decodeRowFast(gr, cur, prev, prevNeg1, y, 0, grad); err != nil {
			return err
		}
		writeRow(out, y*width*bytesPerSample, cur[:width], bytesPerSample)
		prevNeg1 = prev[0]
		cur, prev = prev, cur
	}
	return nil
}

// decodeLineInterleavedFast decodes an ILV 1 scan: one component line at a
// time, each written straight into the interleaved output.
func (dec *Decoder) decodeLineInterleavedFast(gr *GolombReader, out []byte, bytesPerSample int) error {
	comps := dec.components
	width, height := dec.width, dec.height
	if comps <= 1 || comps > 3 || len(out) < width*height*comps*bytesPerSample {
		pixels := acquirePixelInts(width * height * comps)
		defer releasePixelInts(pixels)
		if err := dec.decodeLineInterleaved(gr, pixels); err != nil {
			return err
		}
		writePixelsToBytes(out, pixels, dec.maxVal, bytesPerSample)
		return nil
	}

	gradTable := acquireGradientTable(dec.traits.MaxVal, dec.near, dec.traits.T1, dec.traits.T2, dec.traits.T3)
	defer releaseGradientTable(gradTable)
	grad := gradTable[:]
	// Each component keeps its own row pair: a component line is decoded
	// between lines of the other components.
	var curRows, prevRows [3][]int
	for c := 0; c < comps; c++ {
		curRows[c] = make([]int, width+8)
		prevRows[c] = make([]int, width+8)
	}
	var prevNeg1 [3]int
	var runIndex [3]int
	var decoded [3][]int
	for y := 0; y < height; y++ {
		for comp := 0; comp < comps; comp++ {
			dec.runModeScanner.RunIndex = runIndex[comp]
			if err := dec.decodeRowFast(gr, curRows[comp], prevRows[comp], prevNeg1[comp], y, comp, grad); err != nil {
				return err
			}
			runIndex[comp] = dec.runModeScanner.RunIndex
			prevNeg1[comp] = prevRows[comp][0]
			curRows[comp], prevRows[comp] = prevRows[comp], curRows[comp]
			decoded[comp] = prevRows[comp]
		}
		writeInterleavedRow(out, y*width*comps*bytesPerSample, decoded, comps, width, bytesPerSample)
	}
	return nil
}

// writeRow converts one decoded row into contiguous output bytes. Decoded
// samples are already clamped to [0, maxVal], so the cast is exact.
func writeRow(out []byte, rowStart int, row []int, bytesPerSample int) {
	if bytesPerSample == 1 {
		for x, v := range row {
			out[rowStart+x] = byte(v)
		}
		return
	}
	for x, v := range row {
		binary.LittleEndian.PutUint16(out[rowStart+x*2:], uint16(v))
	}
}

// writeInterleavedRow scatters the decoded component rows of one frame row
// into the interleaved output in a single sequential pass.
func writeInterleavedRow(out []byte, rowStart int, rows [3][]int, comps, width, bytesPerSample int) {
	if bytesPerSample == 1 {
		if comps == 3 {
			r0, r1, r2 := rows[0], rows[1], rows[2]
			p := rowStart
			for x := 0; x < width; x++ {
				out[p] = byte(r0[x])
				out[p+1] = byte(r1[x])
				out[p+2] = byte(r2[x])
				p += 3
			}
			return
		}
		p := rowStart
		for x := 0; x < width; x++ {
			for c := 0; c < comps; c++ {
				out[p] = byte(rows[c][x])
				p++
			}
		}
		return
	}
	if comps == 3 {
		r0, r1, r2 := rows[0], rows[1], rows[2]
		p := rowStart
		for x := 0; x < width; x++ {
			binary.LittleEndian.PutUint16(out[p:], uint16(r0[x]))
			binary.LittleEndian.PutUint16(out[p+2:], uint16(r1[x]))
			binary.LittleEndian.PutUint16(out[p+4:], uint16(r2[x]))
			p += 6
		}
		return
	}
	p := rowStart
	for x := 0; x < width; x++ {
		for c := 0; c < comps; c++ {
			binary.LittleEndian.PutUint16(out[p:], uint16(rows[c][x]))
			p += 2
		}
	}
}

// writePixelsToBytes converts a whole integer frame to output bytes.
func writePixelsToBytes(out []byte, pixels []int, maxVal, bytesPerSample int) {
	if bytesPerSample == 1 {
		for i, v := range pixels {
			out[i] = byte(max(0, min(maxVal, v)))
		}
		return
	}
	for i, v := range pixels {
		binary.LittleEndian.PutUint16(out[i*2:], uint16(max(0, min(maxVal, v))))
	}
}

// decodeRowFast decodes one row of one component into cur, using prev as the
// previous row and prevNeg1 as the first sample two rows up. cur and prev
// alternate between lines, so cur is fully overwritten.
//
//nolint:gocyclo // the per-sample body is inlined on purpose: call overhead dominates.
func (dec *Decoder) decodeRowFast(gr *GolombReader, cur, prev []int, prevNeg1, y, comp int, grad []int8) error {
	width := dec.width
	// Re-slicing to the row length and the table size lets the bounds prover
	// keep the neighbour loads, the gradient lookups and the store check-free.
	cur = cur[:width]
	// The previous row carries one extra element so the last sample can read
	// its right neighbour without a line-end branch.
	prev = prev[:width+1]
	prev[width] = prev[width-1]
	grad = grad[:gradientTableSize]
	near := dec.near
	nearScale := 2*near + 1
	maxVal, reset := dec.traits.MaxVal, dec.traits.Reset
	// maskSamples marks a lossless decode whose range is a power of two, where
	// the modulo reduction is a mask instead of a wrap and a clamp.
	maskSamples := near == 0 && (maxVal+1)&maxVal == 0
	rangeVal := dec.traits.Range
	limit, qbpp := dec.traits.Limit, dec.traits.Qbpp
	contexts := dec.contextTable.contexts
	gradOffset := maxVal
	escapeLimit := limit - (qbpp + 1)

	// The bit cache and the bit counter live in locals for the whole row: the
	// loop reads and rewrites them six times per sample, and every trip through
	// the reader struct is a load plus a store. They are written back only
	// around the calls that go through the reader (the run path, a cold refill,
	// or an escaped symbol) and once when the row ends.
	cache, valid, bitsRead := gr.readCache, gr.validBits, gr.bitsRead

	dec.runModeScanner.ResetLine()

	x := 0
	for x < width {
		var ra, rb, rc, rd int
		if x > 0 {
			ra = cur[x-1]
			rb = prev[x]
			rc = prev[x-1]
			rd = prev[x+1]
		} else {
			ra = prev[0]
			rb = ra
			rc = prevNeg1
			if width > 1 {
				rd = prev[1]
			} else {
				rd = rb
			}
		}

		predicted := min(max(ra+rb-rc, min(ra, rb)), max(ra, rb))

		q1 := int(grad[(rd-rb+gradOffset)&gradientTableMask])
		q2 := int(grad[(rb-rc+gradOffset)&gradientTableMask])
		q3 := int(grad[(rc-ra+gradOffset)&gradientTableMask])
		qs := (q1*9+q2)*9 + q3

		if qs == 0 {
			gr.readCache, gr.validBits, gr.bitsRead = cache, valid, bitsRead
			processed, err := dec.decodeRunFast(gr, cur, prev, x, ra)
			if err != nil {
				return err
			}
			cache, valid, bitsRead = gr.readCache, gr.validBits, gr.bitsRead
			x += processed
			continue
		}

		// Quantized gradients are bounded by |q| <= 4, so |qs| <= 364 and the
		// sign-symmetric index is always inside the 365-entry table.
		sign := qs >> 63
		contextIdx := (sign ^ qs) - sign
		ctx := &contexts[contextIdx]
		a, b, n, c := int(ctx.A), int(ctx.B), int(ctx.N), int(ctx.C)

		// Smallest k with n<<k >= a: the bit lengths bound the ratio to within
		// one step, so this needs no loop and no cached parameter.
		k := bits.Len32(uint32(a)) - bits.Len32(uint32(n))
		if k < 0 {
			k = 0
		} else if (n << uint(k)) < a {
			k++
		}
		if k > 16 {
			k = 16
		}

		correction := (sign ^ c) - sign
		predictedValue := max(0, min(maxVal, predicted+correction))

		// a <= n means k is zero, so one bit carries a zero error and at lossless
		// two bits also carry -1. Neither moves the bias, so this skips the general
		// reader and the whole correction block.
		if a <= n && valid > 0 {
			consumed := int32(0)
			mapped := 0
			if cache>>63 != 0 {
				consumed = 1
			} else if near == 0 && valid >= 2 && cache&(1<<62) != 0 {
				consumed = 2
				mapped = 1
			}
			if consumed != 0 {
				cache <<= uint(consumed)
				valid -= consumed
				bitsRead += int64(consumed)
				errorValue := -mapped
				if near == 0 {
					errorValue ^= (2*b + n - 1) >> 63
				}
				a -= errorValue
				b += errorValue
				if n == reset {
					a >>= 1
					b >>= 1
					n >>= 1
				}
				n++
				ctx.A, ctx.B, ctx.N = int32(a), int32(b), int32(n)
				reconstructed := predictedValue + (sign^errorValue) - sign
				if near == 0 && (maxVal+1)&maxVal == 0 {
					reconstructed &= maxVal
				} else {
					reconstructed = max(0, min(maxVal, reconstructed))
				}
				cur[x] = reconstructed
				x++
				continue
			}
		}

		// Inline the common symbol read: the unary prefix ends inside the
		// cache and the escape code is out of reach.
		var mappedError int
		var err error
		if valid > 0 {
			zeros := bits.LeadingZeros64(cache)
			if zeros < int(valid) && zeros < escapeLimit {
				// The terminator and the k suffix are consumed together, so the
				// cache shifts once per symbol instead of twice.
				shift := uint(zeros + 1)
				switch {
				case k == 0:
					cache <<= shift
					valid -= int32(shift)
					bitsRead += int64(shift)
					mappedError = zeros
				case int(valid) >= int(shift)+k:
					mappedError = zeros<<uint(k) | int(uint32((cache<<shift)>>(cacheTBitCount-uint(k))))
					cache <<= shift + uint(k)
					valid -= int32(shift) + int32(k)
					bitsRead += int64(shift) + int64(k)
				default:
					gr.readCache = cache << shift
					gr.validBits = valid - int32(shift)
					gr.bitsRead = bitsRead + int64(shift)
					remainder, bitErr := gr.ReadBits(k)
					if bitErr != nil {
						return fmt.Errorf("decode regular at x=%d y=%d comp=%d (bits=%d): %w", x, y, comp, gr.bitsRead, bitErr)
					}
					cache, valid, bitsRead = gr.readCache, gr.validBits, gr.bitsRead
					mappedError = zeros<<uint(k) | int(remainder)
				}
			} else {
				gr.readCache, gr.validBits, gr.bitsRead = cache, valid, bitsRead
				mappedError, err = gr.decodeValueFast(k, limit, qbpp)
				cache, valid, bitsRead = gr.readCache, gr.validBits, gr.bitsRead
			}
		} else {
			gr.readCache, gr.validBits, gr.bitsRead = cache, valid, bitsRead
			mappedError, err = gr.decodeValueFast(k, limit, qbpp)
			cache, valid, bitsRead = gr.readCache, gr.validBits, gr.bitsRead
		}
		if err != nil {
			gr.readCache, gr.validBits, gr.bitsRead = cache, valid, bitsRead
			return fmt.Errorf("decode regular at x=%d y=%d comp=%d (bits=%d): %w", x, y, comp, gr.bitsRead, err)
		}

		// Branchless unmap: the low bit is the sign, and on noisy data this
		// branch mispredicts about half the time.
		errorValue := (mappedError >> 1) ^ -(mappedError & 1)
		if k == 0 && near == 0 && 2*b+n-1 < 0 {
			errorValue ^= -1
		}

		// One multiply serves both the bias accumulator and the reconstruction:
		// scaling by the near-lossless step (1 at lossless) commutes with the
		// sign flip, so the second product would be redundant.
		scaledError := errorValue * nearScale
		errSign := errorValue >> 63
		a += (errorValue ^ errSign) - errSign
		b += scaledError
		if n == reset {
			a >>= 1
			b >>= 1
			n >>= 1
		}
		n++
		// Bias update, branchless. Both tests below are data dependent and
		// flip sign on noisy data, so the two candidate updates are selected
		// with masks. The masks are mutually exclusive because n > 0.
		posMask := ^((b - 1) >> 63)        // -1 when b > 0
		negMask := ((b + n - 1) >> 63)     // -1 when b+n <= 0
		b += (n & negMask) - (n & posMask) // -= n when b > 0, += n when b+n <= 0
		b = min(max(b, 1-n), 0)
		c = max(-128, min(127, c+(posMask&1)-(negMask&1)))
		ctx.A, ctx.B, ctx.N, ctx.C = int32(a), int32(b), int32(n), int32(c)

		signedScaled := (sign ^ scaledError) - sign
		reconstructed := predictedValue + signedScaled
		if maskSamples {
			reconstructed &= maxVal
		} else {
			if reconstructed < -near {
				reconstructed += rangeVal * nearScale
			} else if reconstructed > maxVal+near {
				reconstructed -= rangeVal * nearScale
			}
			reconstructed = max(0, min(maxVal, reconstructed))
		}
		cur[x] = reconstructed
		x++
	}
	gr.readCache, gr.validBits, gr.bitsRead = cache, valid, bitsRead
	return nil
}

// decodeRunFast decodes a run of equal samples into cur and the sample that
// interrupts it; rb comes from the previous row.
//
//nolint:gocyclo // the run path is inlined on purpose: call overhead dominates.
func (dec *Decoder) decodeRunFast(gr *GolombReader, cur, prev []int, x, ra int) (int, error) {
	remaining := dec.width - x
	scanner := dec.runModeScanner
	traits := dec.traits

	// Run length (JPEG-LS A.7.1.2): a unary code where each one bit adds one
	// step of J[RunIndex] to the run length.
	runLength := 0
	for {
		if gr.validBits == 0 {
			if err := gr.fillReadCache(); err != nil {
				return 0, fmt.Errorf("runLength (bits=%d): %w", gr.bitsRead, err)
			}
		}
		bit := int(gr.readCache >> 63)
		gr.readCache <<= 1
		gr.validBits--
		gr.bitsRead++
		if bit == 0 {
			break
		}
		step := 1 << uint(J[scanner.RunIndex])
		count := min(step, remaining-runLength)
		runLength += count
		if count == step {
			scanner.incRunIndex()
		}
		if runLength >= remaining {
			// The run covers the rest of the line.
			for i := x; i < x+runLength; i++ {
				cur[i] = ra
			}
			return runLength, nil
		}
	}
	if j := J[scanner.RunIndex]; j > 0 {
		val, err := gr.ReadBits(j)
		if err != nil {
			return 0, fmt.Errorf("runLength (bits=%d): %w", gr.bitsRead, err)
		}
		runLength += int(val)
	}
	if runLength > remaining {
		// A malformed stream must not write past the line.
		return 0, fmt.Errorf("run length %d exceeds the %d samples left in the line", runLength, remaining)
	}

	// Fill the run by doubling, so the bulk of it is a few vectorised copies;
	// short runs are cheaper as a plain store loop because copy is a call.
	if runLength >= 128 {
		cur[x] = ra
		for filled := 1; filled < runLength; {
			m := min(filled, runLength-filled)
			copy(cur[x+filled:x+filled+m], cur[x:x+m])
			filled += m
		}
	} else {
		// Four stores per iteration: a scalar run fill is store-bound and the
		// runs are usually short, so the loop control is a real share of it.
		i := x
		end := x + runLength
		for ; i+4 <= end; i += 4 {
			cur[i] = ra
			cur[i+1] = ra
			cur[i+2] = ra
			cur[i+3] = ra
		}
		for ; i < end; i++ {
			cur[i] = ra
		}
	}

	// Run interruption sample (JPEG-LS A.7.2): context 1 when the neighbours
	// agree within NEAR, context 0 otherwise.
	interrupt := x + runLength
	rb := prev[interrupt]
	prediction := ra
	useContext0 := false
	if absInt(ra-rb) > traits.Near {
		useContext0 = true
		prediction = rb
	}
	var ctx *RunModeContext
	if useContext0 {
		ctx = scanner.RunModeContexts[0]
	} else {
		ctx = scanner.RunModeContexts[1]
	}
	// The three context helpers are inlined here: this block runs once per run,
	// and on smooth data runs carry most of the scan.
	temp := ctx.A + (ctx.N>>1)*ctx.runInterruptionType
	nTest := ctx.N
	k := 0
	for nTest < temp {
		nTest <<= 1
		k++
		if k > 32 {
			break
		}
	}
	limitMinusJ := traits.Limit - J[scanner.RunIndex] - 1
	mapped, err := gr.decodeValueFast(k, limitMinusJ, traits.Qbpp)
	if err != nil {
		return 0, fmt.Errorf("run interruption (bits=%d): %w", gr.bitsRead, err)
	}
	interruptType := ctx.runInterruptionType
	mappedTemp := mapped + interruptType
	mapBit := mappedTemp & 1
	errAbs := (mappedTemp + mapBit) >> 1
	mapCondition := k != 0 || (2*ctx.NN >= ctx.N)
	var errValue int
	if mapCondition == (mapBit != 0) {
		errValue = -errAbs
	} else {
		errValue = errAbs
	}
	if errValue < 0 {
		ctx.NN++
	}
	ctx.A += (mapped + 1 - interruptType) >> 1
	if ctx.N == traits.Reset {
		ctx.A >>= 1
		ctx.N >>= 1
		ctx.NN >>= 1
	}
	ctx.N++
	if useContext0 {
		errValue = dec.computeErrorValue(errValue * signInt(rb-ra))
	} else {
		errValue = dec.computeErrorValue(errValue)
	}

	// Dequantise the error and clamp the reconstructed sample.
	nearScale := 2*traits.Near + 1
	reconstructed := prediction + errValue*nearScale
	if traits.Near == 0 && (traits.MaxVal+1)&traits.MaxVal == 0 {
		reconstructed &= traits.MaxVal
	} else {
		if reconstructed < -traits.Near {
			reconstructed += traits.Range * nearScale
		} else if reconstructed > traits.MaxVal+traits.Near {
			reconstructed -= traits.Range * nearScale
		}
		reconstructed = max(0, min(traits.MaxVal, reconstructed))
	}
	cur[interrupt] = reconstructed
	scanner.DecRunIndex()
	return runLength + 1, nil
}

// absInt returns the absolute value of n.
func absInt(n int) int {
	sign := n >> 63
	return (n ^ sign) - sign
}
