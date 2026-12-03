package jpegls

// encodeComponentFast encodes a single-component scan. It mirrors
// encodeComponent exactly but keeps the neighbors, predictor, context lookup,
// and bit emission inline; the scan is serially dependent, so every saved
// per-sample call matters.
//
//nolint:gocyclo // the per-sample body is inlined on purpose: call overhead dominates.
func (enc *Encoder) encodeComponentFast(gw *GolombWriter, pixels []int) error {
	if len(pixels) < enc.width*enc.height {
		// Defensive: fall back to the bounds-checked reference loop.
		return enc.encodeComponent(gw, pixels, 0)
	}

	width, height := enc.width, enc.height
	near := enc.near
	nearScale := 2*near + 1
	// Exact reciprocal of nearScale for the near-lossless quantisation. The
	// numerators are below 2^17 and nearScale below 2^17, so a 40-bit shift
	// stays exact while replacing an integer divide on every sample.
	nearRecip := (uint64(1)<<40 + uint64(nearScale) - 1) / uint64(nearScale)
	traits := enc.traits
	maxVal, reset := traits.MaxVal, traits.Reset
	t1, t2, t3 := traits.T1, traits.T2, traits.T3
	rangeVal := traits.Range
	halfRange := (rangeVal + 1) / 2
	limit, qbpp := traits.Limit, traits.Qbpp
	contexts := enc.contextTable.contexts
	scanner := enc.runModeScanner

	// Gradient quantization is a fixed table once the thresholds are known:
	// d ranges over [-maxVal, maxVal].
	gradOffset := maxVal
	gradTable := acquireGradientTable(maxVal, near, t1, t2, t3)
	defer releaseGradientTable(gradTable)
	grad := gradTable[:]

	prevFirstPrev := 0
	prevNeg1 := 0

	for y := 0; y < height; y++ {
		scanner.ResetLine()
		rowStart := y * width
		prevRowStart := rowStart - width
		x := 0
		for x < width {
			idx := rowStart + x
			xSample := pixels[idx]

			var ra, rb, rc, rd int
			if x > 0 {
				ra = pixels[idx-1]
				if y > 0 {
					rb = pixels[prevRowStart+x]
					rc = pixels[prevRowStart+x-1]
					if x < width-1 {
						rd = pixels[prevRowStart+x+1]
					} else {
						rd = rb
					}
				}
			} else {
				ra = prevFirstPrev
				if y > 0 {
					rb = prevFirstPrev
				}
				rc = prevNeg1
				if y > 0 && width > 1 {
					rd = pixels[prevRowStart+1]
				} else {
					rd = rb
				}
			}

			// MED predictor.
			// MED is a clamp of (a+b-c) between min(a,b) and max(a,b); min/max
			// compile to conditional moves, so this stays branch free.
			predicted := min(max(ra+rb-rc, min(ra, rb)), max(ra, rb))

			q1 := int(grad[(rd-rb+gradOffset)&gradientTableMask])
			q2 := int(grad[(rb-rc+gradOffset)&gradientTableMask])
			q3 := int(grad[(rc-ra+gradOffset)&gradientTableMask])
			qs := (q1*9+q2)*9 + q3

			if qs == 0 {
				processed, err := enc.doRunModeFast(gw, pixels, x, y, ra)
				if err != nil {
					return err
				}
				x += processed
				continue
			}

			sign := 0
			if qs < 0 {
				sign = -1
			}
			contextIdx := (sign ^ qs) - sign
			ctx := &contexts[contextIdx]
			a, b, n, c := int(ctx.A), int(ctx.B), int(ctx.N), int(ctx.C)

			// Golomb parameter k: smallest k with N<<k >= A. Local copies keep
			// the loop from reloading the context on every iteration.
			k := int(ctx.k)
			for (n<<uint(k)) < a && k < 16 {
				k++
			}
			for k > 0 && (n<<uint(k-1)) >= a {
				k--
			}

			correction := (sign ^ c) - sign
			predictedValue := max(0, min(maxVal, predicted+correction))

			errorValue := (sign ^ (xSample - predictedValue)) - sign
			// computeErrorValue: quantize (lossless: identity) then modulo range.
			if near != 0 {
				// Branchless: take |errorValue| through the reciprocal, then put
				// the sign back. The branch mispredicts on noisy data.
				branchSign := errorValue >> 63
				branchAbs := (errorValue ^ branchSign) - branchSign
				branchQ := int(uint64(branchAbs+near) * nearRecip >> 40)
				errorValue = (branchQ ^ branchSign) - branchSign
			}
			if errorValue < 0 {
				errorValue += rangeVal
			}
			if errorValue >= halfRange {
				errorValue -= rangeVal
			}

			errorCorrection := 0
			if k == 0 && near == 0 && 2*b+n-1 < 0 {
				errorCorrection = -1
			}
			mappedError := (errorCorrection ^ errorValue)
			mappedError = (mappedError << 1) ^ (mappedError >> 31)

			// Encode the mapped value: unary quotient then k-bit remainder.
			highBits := mappedError >> uint(k)
			if highBits < limit-(qbpp+1) {
				remainder := mappedError & (1<<uint(k) - 1)
				if highBits+1+k <= 31 && k > 0 {
					if !gw.writeBitsFast(uint32(1)<<uint(k)|uint32(remainder), highBits+1+k) {
						if err := gw.WriteBits(uint32(1)<<uint(k)|uint32(remainder), highBits+1+k); err != nil {
							return err
						}
					}
				} else if k == 0 && highBits+1 <= 31 {
					if !gw.writeBitsFast(1, highBits+1) {
						if err := gw.WriteBits(1, highBits+1); err != nil {
							return err
						}
					}
				} else {
					if err := gw.WriteZeros(highBits); err != nil {
						return err
					}
					if !gw.writeBitsFast(1, 1) {
						if err := gw.WriteBits(1, 1); err != nil {
							return err
						}
					}
					if k > 0 {
						if !gw.writeBitsFast(uint32(remainder), k) {
							if err := gw.WriteBits(uint32(remainder), k); err != nil {
								return err
							}
						}
					}
				}
			} else {
				escapeBits := limit - qbpp
				if escapeBits > 31 {
					if err := gw.WriteZeros(31); err != nil {
						return err
					}
					if escapeBits-31-1 > 0 {
						if err := gw.WriteZeros(escapeBits - 31 - 1); err != nil {
							return err
						}
					}
				} else if escapeBits-1 > 0 {
					if err := gw.WriteZeros(escapeBits - 1); err != nil {
						return err
					}
				}
				if !gw.writeBitsFast(1, 1) {
					if err := gw.WriteBits(1, 1); err != nil {
						return err
					}
				}
				value := (mappedError - 1) & (1<<uint(qbpp) - 1)
				if !gw.writeBitsFast(uint32(value), qbpp) {
					if err := gw.WriteBits(uint32(value), qbpp); err != nil {
						return err
					}
				}
			}

			// Update the context statistics.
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
			ctx.A, ctx.B, ctx.N, ctx.C = int32(a), int32(b), int32(n), int32(c)
			ctx.k = int32(k)

			// Reconstruct the sample for later predictions: the signed error is
			// mapped back to the sample domain before dequantizing.
			if near == 0 {
				// Lossless reconstruction equals the source sample, so the
				// pixel already holds the value the next samples need.
				x++
				continue
			}
			dequantizedError := (sign ^ errorValue) - sign
			reconstructed := predictedValue + dequantizedError*nearScale
			if reconstructed < -near {
				reconstructed += rangeVal * nearScale
			} else if reconstructed > maxVal+near {
				reconstructed -= rangeVal * nearScale
			}
			pixels[idx] = max(0, min(maxVal, reconstructed))
			x++
		}

		nextFirst := pixels[rowStart]
		prevNeg1 = prevFirstPrev
		prevFirstPrev = nextFirst
	}

	return nil
}

// doRunModeFast counts a run with incremental indexing. It mirrors doRunMode.
func (enc *Encoder) doRunModeFast(gw *GolombWriter, pixels []int, x, y int, ra int) (int, error) {
	startIdx := y*enc.width + x
	remaining := enc.width - x
	runLength := 0
	for runLength < remaining {
		currIdx := startIdx + runLength
		diff := pixels[currIdx] - ra
		if diff < 0 {
			diff = -diff
		}
		if diff > enc.near {
			break
		}
		pixels[currIdx] = ra
		runLength++
	}

	endOfLine := runLength == remaining
	if err := enc.runModeScanner.EncodeRunLength(gw, runLength, endOfLine); err != nil {
		return 0, err
	}
	if endOfLine {
		return runLength, nil
	}

	interruptIdx := startIdx + runLength
	xInterrupt := pixels[interruptIdx]
	rb := 0
	if y > 0 {
		rb = pixels[interruptIdx-enc.width]
	}
	reconstructed, err := enc.encodeRunInterruptionPixel(gw, xInterrupt, ra, rb)
	if err != nil {
		return 0, err
	}
	pixels[interruptIdx] = reconstructed
	enc.runModeScanner.DecRunIndex()
	return runLength + 1, nil
}
