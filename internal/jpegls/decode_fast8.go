package jpegls

import (
	"encoding/binary"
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
	cur := make([]byte, width)
	prev := make([]byte, width)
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
		curRows[c] = make([]byte, width)
		prevRows[c] = make([]byte, width)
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
		interleave3Rows(out[rowStart:rowStart+width*3], prevRows[0], prevRows[1], prevRows[2])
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
	cur = cur[:width]
	prev = prev[:width]
	grad = grad[:gradientTableSize]
	near := dec.near
	nearScale := 2*near + 1
	maxVal, reset := dec.traits.MaxVal, dec.traits.Reset
	rangeVal := dec.traits.Range
	limit, qbpp := dec.traits.Limit, dec.traits.Qbpp
	contexts := dec.contextTable.contexts
	gradOffset := maxVal

	dec.runModeScanner.ResetLine()

	x := 0
	for x < width {
		var ra, rb, rc, rd int
		if x > 0 {
			ra = int(cur[x-1])
			rb = int(prev[x])
			rc = int(prev[x-1])
			if x < width-1 {
				rd = int(prev[x+1])
			} else {
				rd = rb
			}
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
			processed, err := dec.decodeRunFast8(gr, cur, prev, x, ra)
			if err != nil {
				return err
			}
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

		// Inline the common symbol read: the unary prefix ends inside the
		// cache and the escape code is out of reach.
		var mappedError int
		var err error
		escapeLimit := limit - (qbpp + 1)
		if gr.validBits > 0 {
			zeros := bits.LeadingZeros64(gr.readCache)
			if zeros < int(gr.validBits) && zeros < escapeLimit {
				shift := uint(zeros + 1)
				gr.readCache <<= shift & 63
				gr.validBits -= int32(shift)
				gr.bitsRead += int64(shift)
				if k == 0 {
					mappedError = zeros
				} else if gr.validBits >= int32(k) {
					mappedError = zeros<<(uint(k)&63) | int(uint32(gr.readCache>>(uint(cacheTBitCount-k)&63)))
					gr.readCache <<= uint(k) & 63
					gr.validBits -= int32(k)
					gr.bitsRead += int64(k)
				} else {
					remainder, bitErr := gr.ReadBits(k)
					if bitErr != nil {
						return fmt.Errorf("decode regular at x=%d y=%d comp=%d (bits=%d): %w", x, y, comp, gr.bitsRead, bitErr)
					}
					mappedError = zeros<<(uint(k)&63) | int(remainder)
				}
			} else {
				mappedError, err = gr.decodeValueFast(k, limit, qbpp)
			}
		} else {
			mappedError, err = gr.decodeValueFast(k, limit, qbpp)
		}
		if err != nil {
			return fmt.Errorf("decode regular at x=%d y=%d comp=%d (bits=%d): %w", x, y, comp, gr.bitsRead, err)
		}

		// Branchless unmap: the low bit is the sign, and on noisy data this
		// branch mispredicts about half the time.
		errorValue := (mappedError >> 1) ^ -(mappedError & 1)
		if k == 0 && near == 0 && 2*b+n-1 < 0 {
			errorValue ^= -1
		}

		errSign := errorValue >> 63
		a += (errorValue ^ errSign) - errSign
		b += errorValue * nearScale
		if n == reset {
			a >>= 1
			b >>= 1
			n >>= 1
		}
		n++
		if b+n <= 0 {
			b += n
			if b <= -n {
				b = -n + 1
			}
			if c > -128 {
				c--
			}
		} else if b > 0 {
			b -= n
			if b > 0 {
				b = 0
			}
			if c < 127 {
				c++
			}
		}
		ctx.A, ctx.B, ctx.N, ctx.C = int32(a), int32(b), int32(n), int32(c)

		signedError := (sign ^ errorValue) - sign
		reconstructed := predictedValue + signedError*nearScale
		if near == 0 && (maxVal+1)&maxVal == 0 {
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

	// Run length (JPEG-LS A.7.1.2): a unary code where each one bit adds one
	// step of J[RunIndex] to the run length. The one bits at the head of the
	// cache are counted once and only the step bookkeeping stays per bit, so the
	// per-bit cache shift and counter updates leave the loop.
	runLength := 0
	for {
		if gr.validBits == 0 {
			if err := gr.fillReadCache(); err != nil {
				return 0, fmt.Errorf("runLength (bits=%d): %w", gr.bitsRead, err)
			}
		}
		ones := bits.LeadingZeros64(^gr.readCache)
		if ones > int(gr.validBits) {
			ones = int(gr.validBits)
		}
		consumed := 0
		filled := false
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
		if !filled && consumed == ones && ones < int(gr.validBits) {
			consumed++
		}
		gr.readCache <<= uint(consumed) & 63
		gr.validBits -= int32(consumed)
		gr.bitsRead += int64(consumed)
		if filled || consumed > ones || ones < int(gr.validBits) {
			if runLength >= remaining {
				for i := x; i < x+runLength; i++ {
					cur[i] = byte(ra)
				}
				return runLength, nil
			}
			break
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
		cur[x] = byte(ra)
		for filled := 1; filled < runLength; {
			m := min(filled, runLength-filled)
			copy(cur[x+filled:x+filled+m], cur[x:x+m])
			filled += m
		}
	} else {
		// Eight samples per store: the row is bytes, so one 64-bit store fills
		// eight of them and the fill stops being store-bound.
		pattern := uint64(byte(ra)) * 0x0101010101010101
		i := x
		end := x + runLength
		for ; i+8 <= end; i += 8 {
			binary.LittleEndian.PutUint64(cur[i:], pattern)
		}
		for ; i < end; i++ {
			cur[i] = byte(ra)
		}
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
	cur[interrupt] = byte(reconstructed)
	scanner.DecRunIndex()
	return runLength + 1, nil
}
