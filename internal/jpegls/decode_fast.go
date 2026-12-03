package jpegls

import (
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
func (dec *Decoder) gradientTable() []int8 {
	maxVal := dec.traits.MaxVal
	grad := make([]int8, 2*maxVal+1)
	near, t1, t2, t3 := dec.near, dec.traits.T1, dec.traits.T2, dec.traits.T3
	for d := -maxVal; d <= maxVal; d++ {
		grad[d+maxVal] = int8(quantizeGrad(d, near, t1, t2, t3))
	}
	return grad
}

// decodeComponentFast decodes a single-component scan.
func (dec *Decoder) decodeComponentFast(gr *GolombReader, pixels []int) error {
	if len(pixels) < dec.width*dec.height {
		return dec.decodeComponent(gr, pixels, 0)
	}
	grad := dec.gradientTable()
	prevFirstPrev := 0
	prevNeg1 := 0
	for y := 0; y < dec.height; y++ {
		if err := dec.decodeLineFast(gr, pixels, y, 0, 1, 0, grad, &prevFirstPrev, &prevNeg1); err != nil {
			return err
		}
	}
	return nil
}

// decodeLineInterleavedFast decodes an ILV 1 scan: one component line at a time.
func (dec *Decoder) decodeLineInterleavedFast(gr *GolombReader, pixels []int) error {
	stride := dec.components
	grad := dec.gradientTable()
	var prevFirstPrev, prevNeg1 [3]int
	var runIndex [3]int
	for y := 0; y < dec.height; y++ {
		for comp := 0; comp < dec.components; comp++ {
			dec.runModeScanner.RunIndex = runIndex[comp]
			if err := dec.decodeLineFast(gr, pixels, y, comp, stride, comp, grad, &prevFirstPrev[comp], &prevNeg1[comp]); err != nil {
				return err
			}
			runIndex[comp] = dec.runModeScanner.RunIndex
		}
	}
	return nil
}

// decodeLineFast decodes one line of one component with the neighbors,
// prediction, context lookup, and symbol read kept inline.
func (dec *Decoder) decodeLineFast(gr *GolombReader, pixels []int, y, comp, stride, offset int, grad []int8, prevFirstPrev, prevNeg1 *int) error {
	width := dec.width
	near := dec.near
	nearScale := 2*near + 1
	maxVal, reset := dec.traits.MaxVal, dec.traits.Reset
	rangeVal := dec.traits.Range
	limit, qbpp := dec.traits.Limit, dec.traits.Qbpp
	contexts := dec.contextTable.contexts
	gradOffset := maxVal

	dec.runModeScanner.ResetLine()

	rowStart := y * width * stride
	prevRowStart := rowStart - width*stride
	x := 0
	for x < width {
		idx := rowStart + x*stride + offset

		var ra, rb, rc, rd int
		if x > 0 {
			ra = pixels[idx-stride]
			if y > 0 {
				rb = pixels[prevRowStart+x*stride+offset]
				rc = pixels[prevRowStart+(x-1)*stride+offset]
				if x < width-1 {
					rd = pixels[prevRowStart+(x+1)*stride+offset]
				} else {
					rd = rb
				}
			}
		} else {
			ra = *prevFirstPrev
			if y > 0 {
				rb = *prevFirstPrev
			}
			rc = *prevNeg1
			if y > 0 && width > 1 {
				rd = pixels[prevRowStart+stride+offset]
			} else {
				rd = rb
			}
		}

		predicted := min(max(ra+rb-rc, min(ra, rb)), max(ra, rb))

		q1 := int(grad[rd-rb+gradOffset])
		q2 := int(grad[rb-rc+gradOffset])
		q3 := int(grad[rc-ra+gradOffset])
		qs := (q1*9+q2)*9 + q3

		if qs == 0 {
			processed, err := dec.doRunModeFast(gr, pixels, x, y, stride, offset, ra)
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
		ctx := contexts[contextIdx]
		a, b, n, c := ctx.A, ctx.B, ctx.N, ctx.C

		// Smallest k with n<<k >= a, i.e. ceil(log2(ceil(a/n))); a may have
		// decayed to zero, hence the clamp of the ratio at one.
		k := min(bits.Len(uint(max(1, (a+n-1)/n)-1)), 16)

		correction := (sign ^ c) - sign
		predictedValue := max(0, min(maxVal, predicted+correction))

		mappedError, err := gr.decodeValueFast(k, limit, qbpp)
		if err != nil {
			return fmt.Errorf("decode regular at x=%d y=%d comp=%d (bits=%d): %w", x, y, comp, gr.bitsRead, err)
		}

		var errorValue int
		if (mappedError & 1) == 0 {
			errorValue = mappedError >> 1
		} else {
			errorValue = -((mappedError + 1) >> 1)
		}
		if k == 0 && near == 0 && 2*b+n-1 < 0 {
			errorValue ^= -1
		}

		if errorValue < 0 {
			a -= errorValue
		} else {
			a += errorValue
		}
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
		ctx.A, ctx.B, ctx.N, ctx.C = a, b, n, c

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
		pixels[idx] = reconstructed
		x++
	}

	firstIdx := rowStart + offset
	if firstIdx < len(pixels) {
		nextFirst := pixels[firstIdx]
		*prevNeg1 = *prevFirstPrev
		*prevFirstPrev = nextFirst
	}
	return nil
}

// doRunModeFast decodes a run with the same semantics as doRunMode.
func (dec *Decoder) doRunModeFast(gr *GolombReader, pixels []int, x, y, stride, offset int, ra int) (int, error) {
	startIdx := y*dec.width + x
	remaining := dec.width - x

	runLength, err := dec.runModeScanner.DecodeRunLength(gr, remaining)
	if err != nil {
		return 0, fmt.Errorf("runLength (bits=%d): %w", gr.bitsRead, err)
	}
	end := (startIdx + runLength) * stride
	for p := startIdx*stride + offset; p < end; p += stride {
		pixels[p] = ra
	}
	if runLength >= remaining {
		return runLength, nil
	}

	interruptIdx := (startIdx + runLength) * stride
	rb := 0
	if y > 0 {
		rb = pixels[interruptIdx-dec.width*stride+offset]
	}
	reconstructed, err := dec.decodeRunInterruptionPixel(gr, ra, rb)
	if err != nil {
		return 0, err
	}
	pixels[interruptIdx+offset] = reconstructed
	dec.runModeScanner.DecRunIndex()
	return runLength + 1, nil
}
