package jpegls

import (
	"fmt"
	"math/bits"
)

// The 8-bit sample loops below mirror the generic ones in decode_fast.go with
// byte rows: a decoded sample is a byte there, the run fill is a byte fill, and
// the finished rows can be interleaved without a conversion pass.

// decodeComponentFast8 decodes a single-component 8-bit scan and copies each
// finished row to the output.
func (dec *Decoder) decodeComponentFast8(gr *GolombReader, out []byte) error {
	width, height := dec.width, dec.height
	if dec.components != 1 || len(out) < width*height {
		return dec.decodeComponentFast(gr, out, 1)
	}
	gradTable := acquireGradientTable(dec.traits.MaxVal, dec.near, dec.traits.T1, dec.traits.T2, dec.traits.T3)
	defer releaseGradientTable(gradTable)
	grad := gradTable[:]
	// The run fill stores whole 64-bit words, so the rows carry eight bytes of
	// padding past the line; the decoder never reads them.
	cur := make([]byte, width+8)
	prev := make([]byte, width+8)
	prevNeg1 := 0
	for y := 0; y < height; y++ {
		if err := dec.decodeRowFast8(gr, cur, prev, prevNeg1, y, 0, grad); err != nil {
			return err
		}
		copy(out[y*width:], cur[:width])
		prevNeg1 = int(prev[0])
		cur, prev = prev, cur
	}
	return nil
}

// decodeLineInterleavedFast8 decodes an ILV 1 eight-bit scan: one component
// line at a time into byte rows, then the three rows are interleaved into the
// output.
func (dec *Decoder) decodeLineInterleavedFast8(gr *GolombReader, out []byte) error {
	comps := dec.components
	width, height := dec.width, dec.height
	if comps != 3 || len(out) < width*height*comps {
		return dec.decodeLineInterleavedFast(gr, out, 1)
	}
	gradTable := acquireGradientTable(dec.traits.MaxVal, dec.near, dec.traits.T1, dec.traits.T2, dec.traits.T3)
	defer releaseGradientTable(gradTable)
	grad := gradTable[:]
	var curRows, prevRows [3][]byte
	for c := 0; c < comps; c++ {
		curRows[c] = make([]byte, width+8)
		prevRows[c] = make([]byte, width+8)
	}
	var prevNeg1 [3]int
	var runIndex [3]int
	for y := 0; y < height; y++ {
		for comp := 0; comp < comps; comp++ {
			dec.runModeScanner.RunIndex = runIndex[comp]
			if err := dec.decodeRowFast8(gr, curRows[comp], prevRows[comp], prevNeg1[comp], y, comp, grad); err != nil {
				return err
			}
			runIndex[comp] = dec.runModeScanner.RunIndex
			prevNeg1[comp] = int(prevRows[comp][0])
			curRows[comp], prevRows[comp] = prevRows[comp], curRows[comp]
		}
		rowStart := y * width * comps
		interleave3Rows(out[rowStart:rowStart+width*3], prevRows[0][:width], prevRows[1][:width], prevRows[2][:width])
	}
	return nil
}

// decodeRowFast decodes one row of one component into cur, using prev as the
// previous row and prevNeg1 as the first sample two rows up. cur and prev
// alternate between lines, so cur is fully overwritten.
//
//nolint:gocyclo // the per-sample body is inlined on purpose: call overhead dominates.
func (dec *Decoder) decodeRowFast8(gr *GolombReader, cur, prev []byte, prevNeg1, y, comp int, grad []int8) error {
	width := dec.width
	// Re-slicing to the row length and the table size lets the bounds prover
	// keep the neighbour loads, the gradient lookups and the store check-free.
	cur = cur[:width+8]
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
	// The bit cache lives in locals while the row runs: every sample reads and
	// writes it, and reader fields would make that memory traffic.
	cache, valid, bitCount := gr.readCache, gr.validBits, gr.bitsRead

	dec.runModeScanner.ResetLine()

	x := 0
	for x < width {
		var ra, rb, rc, rd int
		if x > 0 {
			ra = int(cur[x-1])
			rb = int(prev[x])
			rc = int(prev[x-1])
			rd = int(prev[x+1])
		} else {
			ra = int(prev[0])
			rb = ra
			rc = prevNeg1
			if width > 1 {
				rd = int(prev[1])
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
			storeCache(gr, cache, valid, bitCount)
			processed, err := dec.decodeRunFast8(gr, cur, prev, x, ra)
			if err != nil {
				return err
			}
			cache, valid, bitCount = loadCache(gr)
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
		} else if (n << (uint(k) & 63)) < a {
			k++
		}
		if k > 16 {
			k = 16
		}

		correction := (sign ^ c) - sign
		predictedValue := max(0, min(maxVal, predicted+correction))

		// a <= n means k is zero, so one bit carries a zero error and at
		// lossless two bits also carry -1. Neither moves the bias, so this
		// skips the general reader and the whole correction block.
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
				bitCount += int64(consumed)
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
				cur[x] = byte(reconstructed)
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
					cache <<= shift & 63
					valid -= int32(shift)
					bitCount += int64(shift)
					mappedError = zeros
				case int(valid) >= int(shift)+k:
					mappedError = zeros<<(uint(k)&63) | int(uint32((cache<<(shift&63))>>(uint(cacheTBitCount-k)&63)))
					cache <<= (shift + uint(k)) & 63
					valid -= int32(shift) + int32(k)
					bitCount += int64(shift) + int64(k)
				default:
					storeCache(gr, cache<<(shift&63), valid-int32(shift), bitCount+int64(shift))
					remainder, bitErr := gr.ReadBits(k)
					cache, valid, bitCount = loadCache(gr)
					if bitErr != nil {
						return fmt.Errorf("decode regular at x=%d y=%d comp=%d (bits=%d): %w", x, y, comp, bitCount, bitErr)
					}
					mappedError = zeros<<(uint(k)&63) | int(remainder)
				}
			} else {
				storeCache(gr, cache, valid, bitCount)
				mappedError, err = gr.decodeValueFast(k, limit, qbpp)
				cache, valid, bitCount = loadCache(gr)
			}
		} else {
			storeCache(gr, cache, valid, bitCount)
			mappedError, err = gr.decodeValueFast(k, limit, qbpp)
			cache, valid, bitCount = loadCache(gr)
		}
		if err != nil {
			return fmt.Errorf("decode regular at x=%d y=%d comp=%d (bits=%d): %w", x, y, comp, bitCount, err)
		}

		// Branchless unmap: the low bit is the sign, and on noisy data this
		// branch mispredicts about half the time.
		errorValue := (mappedError >> 1) ^ -(mappedError & 1)
		if k == 0 && near == 0 {
			errorValue ^= (2*b + n - 1) >> 63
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
		cur[x] = byte(reconstructed)
		x++
	}
	storeCache(gr, cache, valid, bitCount)
	return nil
}

// decodeRunFast decodes a run of equal samples into cur and the sample that
// interrupts it; rb comes from the previous row.
//
//nolint:gocyclo // the run path is inlined on purpose: call overhead dominates.
func (dec *Decoder) decodeRunFast8(gr *GolombReader, cur, prev []byte, x, ra int) (int, error) {
	remaining := dec.width - x
	scanner := dec.runModeScanner
	traits := dec.traits
	cache, valid, bitCount := gr.readCache, gr.validBits, gr.bitsRead

	// Run length (JPEG-LS A.7.1.2): a unary code where each one bit adds one
	// step of J[RunIndex] to the run length. The one bits at the head of the
	// cache are counted once and only the step bookkeeping stays per bit, so the
	// per-bit cache shift and counter updates leave the loop.
	runLength := 0
	for {
		if valid == 0 {
			var err error
			cache, valid, bitCount, err = fillCache(gr, cache, valid, bitCount)
			if err != nil {
				return 0, fmt.Errorf("runLength (bits=%d): %w", gr.bitsRead, err)
			}
		}
		ones := bits.LeadingZeros64(^cache)
		if ones > int(valid) {
			ones = int(valid)
		}
		consumed := 0
		filled := false
		if r := scanner.RunIndex; ones > 0 && r+ones <= 31 {
			// Every one-bit is a full step, so a group below the J[31] cap is
			// one table lookup. Groups that would fill the line stay on the
			// scalar path below, which clips the final step.
			if added := runStepSum[r+ones] - runStepSum[r]; runLength+added < remaining {
				runLength += added
				scanner.RunIndex = r + ones
				consumed = ones
			}
		}
		for consumed < ones {
			step := 1 << (uint(J[scanner.RunIndex]) & 63)
			count := min(step, remaining-runLength)
			runLength += count
			if count == step {
				scanner.incRunIndex()
			}
			consumed++
			if runLength >= remaining {
				filled = true
				break
			}
		}
		// The zero bit that closes the unary code is consumed when the run did
		// not fill the line; otherwise the ones up to that point are all of it.
		if !filled && consumed == ones && ones < int(valid) {
			consumed++
		}
		cache <<= uint(consumed) & 63
		valid -= int32(consumed)
		bitCount += int64(consumed)
		if filled || consumed > ones || ones < int(valid) {
			if runLength >= remaining {
				fillRunBytes(cur, x, runLength, byte(ra))
				storeCache(gr, cache, valid, bitCount)
				return runLength, nil
			}
			break
		}
	}
	if j := J[scanner.RunIndex]; j > 0 {
		if valid >= int32(j) {
			val := uint32(cache >> (uint(cacheTBitCount-j) & 63))
			cache <<= uint(j) & 63
			valid -= int32(j)
			bitCount += int64(j)
			runLength += int(val)
		} else {
			storeCache(gr, cache, valid, bitCount)
			val, err := gr.ReadBits(j)
			cache, valid, bitCount = loadCache(gr)
			if err != nil {
				return 0, fmt.Errorf("runLength (bits=%d): %w", gr.bitsRead, err)
			}
			runLength += int(val)
		}
	}
	if runLength > remaining {
		// A malformed stream must not write past the line.
		storeCache(gr, cache, valid, bitCount)
		return 0, fmt.Errorf("run length %d exceeds the %d samples left in the line", runLength, remaining)
	}

	// Fill the run by doubling, so the bulk of it is a few vectorised copies;
	// short runs are cheaper as a plain store loop because copy is a call.
	if runLength >= 128 {
		cur[x] = byte(ra)
		for filled := 1; filled < runLength; {
			m := min(filled, runLength-filled)
			copy(cur[x+filled:x+filled+m], cur[x:x+m])
			filled += m
		}
	} else {
		fillRunBytes(cur, x, runLength, byte(ra))
	}

	// Run interruption sample (JPEG-LS A.7.2): context 1 when the neighbours
	// agree within NEAR, context 0 otherwise.
	interrupt := x + runLength
	rb := int(prev[interrupt])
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

	// The interruption value comes through the same local cache: one unary
	// prefix and, usually, a remainder that is still in the cache.
	highBits := 0
	for {
		if valid > 0 {
			zeros := bits.LeadingZeros64(cache)
			if zeros < int(valid) {
				shift := uint(zeros + 1)
				cache <<= shift & 63
				valid -= int32(shift)
				bitCount += int64(shift)
				highBits += zeros
				break
			}
			highBits += int(valid)
			bitCount += int64(valid)
			valid = 0
			cache = 0
		}
		var err error
		cache, valid, bitCount, err = fillCache(gr, cache, valid, bitCount)
		if err != nil {
			return 0, fmt.Errorf("run interruption (bits=%d): %w", gr.bitsRead, err)
		}
	}
	var mapped int
	if highBits >= limitMinusJ-(traits.Qbpp+1) {
		storeCache(gr, cache, valid, bitCount)
		val, err := gr.ReadBits(traits.Qbpp)
		cache, valid, bitCount = loadCache(gr)
		if err != nil {
			return 0, fmt.Errorf("run interruption (bits=%d): %w", gr.bitsRead, err)
		}
		mapped = int(val) + 1
	} else if k == 0 {
		mapped = highBits
	} else if valid >= int32(k) {
		remainder := uint32(cache >> (uint(cacheTBitCount-k) & 63))
		cache <<= uint(k) & 63
		valid -= int32(k)
		bitCount += int64(k)
		mapped = (highBits << uint(k)) + int(remainder)
	} else {
		storeCache(gr, cache, valid, bitCount)
		remainder, err := gr.ReadBits(k)
		cache, valid, bitCount = loadCache(gr)
		if err != nil {
			return 0, fmt.Errorf("run interruption (bits=%d): %w", gr.bitsRead, err)
		}
		mapped = (highBits << uint(k)) + int(remainder)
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
	cur[interrupt] = byte(reconstructed)
	storeCache(gr, cache, valid, bitCount)
	scanner.DecRunIndex()
	return runLength + 1, nil
}
