package jpegls

// encodeSampleInterleavedFast encodes an ILV 2 scan for three components. It
// mirrors encodeSampleInterleaved but keeps the neighbor fetch, quantization,
// context lookup, symbol coding, and statistics update inline.
//
//nolint:gocyclo // the per-sample body is inlined on purpose: call overhead dominates.
func (enc *Encoder) encodeSampleInterleavedFast(gw *GolombWriter, pixels []int) error {
	const comps = 3
	width, height := enc.width, enc.height
	if enc.components != comps || len(pixels) < width*height*comps {
		return enc.encodeSampleInterleaved(gw, pixels)
	}

	near := enc.near
	nearScale := 2*near + 1
	// Exact reciprocal of nearScale for the near-lossless quantisation; see
	// encodeComponentFast.
	nearRecip := (uint64(1)<<40 + uint64(nearScale) - 1) / uint64(nearScale)
	traits := enc.traits
	maxVal, reset := traits.MaxVal, traits.Reset
	t1, t2, t3 := traits.T1, traits.T2, traits.T3
	rangeVal := traits.Range
	halfRange := (rangeVal + 1) / 2
	limit, qbpp := traits.Limit, traits.Qbpp
	contexts := enc.contextTable.contexts
	scanner := enc.runModeScanner

	gradOffset := maxVal
	gradTable := acquireGradientTable(maxVal, near, t1, t2, t3)
	defer releaseGradientTable(gradTable)
	grad := gradTable[:]

	var prevFirstPrev, prevPrevFirst [comps]int
	rowStride := width * comps
	// left and prevLeft carry the two neighbours that are already known from
	// the previous pixel: curated below, they replace two loads per component.
	var left, prevLeft, nextLeft [comps]int

	for y := 0; y < height; y++ {
		scanner.ResetLine()
		rowStart := y * rowStride
		prevRowStart := rowStart - rowStride
		for c := 0; c < comps; c++ {
			left[c] = prevFirstPrev[c]
			prevLeft[c] = prevPrevFirst[c]
		}
		// The three arrays are fully assigned before they are read, so they are
		// declared once per row instead of being zeroed on every pixel.
		var rb, rd, qs [comps]int
		x := 0
		for x < width {
			pixelIdx := rowStart + x*comps
			prevPixelIdx := prevRowStart + x*comps
			// The pixel's components are contiguous, so one reslice replaces the
			// per-component bounds check on the read and the write below.
			px := pixels[pixelIdx : pixelIdx+comps]
			for c := 0; c < comps; c++ {
				if y > 0 {
					rb[c] = pixels[prevPixelIdx+c]
					if x < width-1 {
						rd[c] = pixels[prevPixelIdx+comps+c]
					} else {
						rd[c] = rb[c]
					}
				} else {
					rb[c] = 0
					rd[c] = 0
				}
				q1 := int(grad[(rd[c]-rb[c]+gradOffset)&gradientTableMask])
				q2 := int(grad[(rb[c]-prevLeft[c]+gradOffset)&gradientTableMask])
				q3 := int(grad[(prevLeft[c]-left[c]+gradOffset)&gradientTableMask])
				qs[c] = (q1*9+q2)*9 + q3
			}

			if qs[0] == 0 && qs[1] == 0 && qs[2] == 0 {
				processed, err := enc.encodeSampleRunMode(gw, pixels, x, y, prevFirstPrev)
				if err != nil {
					return err
				}
				x += processed
				if x > 0 {
					for c := 0; c < comps; c++ {
						left[c] = pixels[rowStart+(x-1)*comps+c]
						if y > 0 {
							prevLeft[c] = pixels[prevRowStart+(x-1)*comps+c]
						} else {
							prevLeft[c] = 0
						}
					}
				} else {
					for c := 0; c < comps; c++ {
						left[c] = prevFirstPrev[c]
						prevLeft[c] = prevPrevFirst[c]
					}
				}
				continue
			}

			for c := 0; c < comps; c++ {
				ctxQS := qs[c]
				sign := 0
				if ctxQS < 0 {
					sign = -1
				}
				contextIdx := (sign ^ ctxQS) - sign
				ctx := &contexts[contextIdx]
				a, b, n, ctxC := int(ctx.A), int(ctx.B), int(ctx.N), int(ctx.C)

				k := int(ctx.k)
				for (n<<uint(k)) < a && k < 16 {
					k++
				}
				for k > 0 && (n<<uint(k-1)) >= a {
					k--
				}

				correction := (sign ^ ctxC) - sign
				predicted := min(max(left[c]+rb[c]-prevLeft[c], min(left[c], rb[c])), max(left[c], rb[c]))
				sample := px[c]
				predictedValue := max(0, min(maxVal, predicted+correction))

				errorValue := (sign ^ (sample - predictedValue)) - sign
				if near != 0 {
					// Branchless: take |errorValue| through the reciprocal, then
					// put the sign back. The branch mispredicts on noisy data.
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
				mappedError := errorCorrection ^ errorValue
				mappedError = (mappedError << 1) ^ (mappedError >> 31)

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
					if ctxC > -128 {
						ctxC--
					}
				} else if b > 0 {
					b -= n
					if b > 0 {
						b = 0
					}
					if ctxC < 127 {
						ctxC++
					}
				}
				ctx.A, ctx.B, ctx.N, ctx.C = int32(a), int32(b), int32(n), int32(ctxC)
				ctx.k = int32(k)

				if near == 0 {
					// Lossless reconstruction equals the source sample.
					nextLeft[c] = sample
					continue
				}
				dequantizedError := (sign ^ errorValue) - sign
				reconstructed := predictedValue + dequantizedError*nearScale
				if reconstructed < -near {
					reconstructed += rangeVal * nearScale
				} else if reconstructed > maxVal+near {
					reconstructed -= rangeVal * nearScale
				}
				reconstructed = max(0, min(maxVal, reconstructed))
				px[c] = reconstructed
				nextLeft[c] = reconstructed
			}
			for c := 0; c < comps; c++ {
				prevLeft[c] = rb[c]
				left[c] = nextLeft[c]
			}
			x++
		}

		for c := 0; c < comps; c++ {
			prevPrevFirst[c] = prevFirstPrev[c]
			prevFirstPrev[c] = pixels[rowStart+c]
		}
	}

	return nil
}
