package jpegls

import "fmt"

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
	traits := enc.traits
	maxVal, reset := traits.MaxVal, traits.Reset
	t1, t2, t3 := traits.T1, traits.T2, traits.T3
	rangeVal := traits.Range
	halfRange := (rangeVal + 1) / 2
	limit, qbpp := traits.Limit, traits.Qbpp
	contexts := enc.contextTable.contexts
	scanner := enc.runModeScanner

	gradOffset := maxVal
	grad := make([]int8, 2*maxVal+1)
	for d := -maxVal; d <= maxVal; d++ {
		grad[d+gradOffset] = int8(quantizeGrad(d, near, t1, t2, t3))
	}

	var prevFirstPrev, prevPrevFirst [comps]int
	rowStride := width * comps

	for y := 0; y < height; y++ {
		scanner.ResetLine()
		rowStart := y * rowStride
		prevRowStart := rowStart - rowStride
		x := 0
		for x < width {
			var ra, rb, rc, rd [comps]int
			var qs [comps]int
			pixelIdx := rowStart + x*comps
			prevPixelIdx := prevRowStart + x*comps
			for c := 0; c < comps; c++ {
				if x > 0 {
					ra[c] = pixels[pixelIdx-comps+c]
					if y > 0 {
						rb[c] = pixels[prevPixelIdx+c]
						rc[c] = pixels[prevPixelIdx-comps+c]
						if x < width-1 {
							rd[c] = pixels[prevPixelIdx+comps+c]
						} else {
							rd[c] = rb[c]
						}
					}
				} else {
					ra[c] = prevFirstPrev[c]
					if y > 0 {
						rb[c] = prevFirstPrev[c]
					}
					rc[c] = prevPrevFirst[c]
					if y > 0 && width > 1 {
						rd[c] = pixels[prevRowStart+comps+c]
					} else {
						rd[c] = rb[c]
					}
				}
				q1 := int(grad[rd[c]-rb[c]+gradOffset])
				q2 := int(grad[rb[c]-rc[c]+gradOffset])
				q3 := int(grad[rc[c]-ra[c]+gradOffset])
				qs[c] = (q1*9+q2)*9 + q3
			}

			if qs[0] == 0 && qs[1] == 0 && qs[2] == 0 {
				processed, err := enc.encodeSampleRunMode(gw, pixels, x, y, prevFirstPrev, prevPrevFirst)
				if err != nil {
					return err
				}
				x += processed
				continue
			}

			for c := 0; c < comps; c++ {
				ctxQS := qs[c]
				sign := 0
				if ctxQS < 0 {
					sign = -1
				}
				contextIdx := (sign ^ ctxQS) - sign
				if contextIdx < 0 || contextIdx >= len(contexts) {
					return fmt.Errorf("context index %d out of bounds [0, %d)", contextIdx, len(contexts))
				}
				ctx := contexts[contextIdx]
				a, b, n, ctxC := ctx.A, ctx.B, ctx.N, ctx.C

				k := ctx.k
				for (n<<uint(k)) < a && k < 16 {
					k++
				}
				for k > 0 && (n<<uint(k-1)) >= a {
					k--
				}

				correction := (sign ^ ctxC) - sign
				predicted := min(max(ra[c]+rb[c]-rc[c], min(ra[c], rb[c])), max(ra[c], rb[c]))
				index := pixelIdx + c
				sample := pixels[index]
				predictedValue := max(0, min(maxVal, predicted+correction))

				errorValue := (sign ^ (sample - predictedValue)) - sign
				if near != 0 {
					if errorValue > 0 {
						errorValue = (errorValue + near) / nearScale
					} else {
						errorValue = -(near - errorValue) / nearScale
					}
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
						if err := gw.WriteBits(uint32(1)<<uint(k)|uint32(remainder), highBits+1+k); err != nil {
							return err
						}
					} else if k == 0 && highBits+1 <= 31 {
						if err := gw.WriteBits(1, highBits+1); err != nil {
							return err
						}
					} else {
						if err := gw.WriteZeros(highBits); err != nil {
							return err
						}
						if err := gw.WriteBits(1, 1); err != nil {
							return err
						}
						if k > 0 {
							if err := gw.WriteBits(uint32(remainder), k); err != nil {
								return err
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
					if err := gw.WriteBits(1, 1); err != nil {
						return err
					}
					value := (mappedError - 1) & (1<<uint(qbpp) - 1)
					if err := gw.WriteBits(uint32(value), qbpp); err != nil {
						return err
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
				ctx.A, ctx.B, ctx.N, ctx.C = a, b, n, ctxC
				ctx.k = k

				dequantizedError := (sign ^ errorValue) - sign
				reconstructed := predictedValue + dequantizedError*nearScale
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
				pixels[index] = reconstructed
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
