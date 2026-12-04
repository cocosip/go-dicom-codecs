package jpegls

import (
	"encoding/binary"
	"fmt"
	"math/bits"
)

// decodeSampleInterleavedFast decodes an ILV 2 scan (three components per
// sample) straight into the output buffer.
//
// The reference path recomputes a neighbour offset with two multiplications for
// every fetch and routes every sample through several method calls; this one
// keeps the current and previous line in compact row buffers, resolves the
// neighbours with plain indices, and inlines the symbol read, the context
// update, and the output store. Because a sample-interleaved frame is laid out
// exactly like the output, the samples are written where they belong and no
// separate conversion pass is needed.
//
//nolint:gocyclo // the per-sample body is inlined on purpose: call overhead dominates.
func (dec *Decoder) decodeSampleInterleavedFast(gr *GolombReader, out []byte, bytesPerSample int) error {
	const comps = 3
	width, height := dec.width, dec.height
	near := dec.near
	nearScale := 2*near + 1
	traits := dec.traits
	maxVal, reset := traits.MaxVal, traits.Reset
	rangeVal := traits.Range
	limit, qbpp := traits.Limit, traits.Qbpp
	contexts := dec.contextTable.contexts
	scanner := dec.runModeScanner
	// The bit cache stays in locals across the scan: every component sample
	// reads and writes it, and reader fields would be memory traffic.
	cache, valid, bitCount := gr.readCache, gr.validBits, gr.bitsRead

	gradOffset := maxVal
	gradTable := acquireGradientTable(maxVal, near, traits.T1, traits.T2, traits.T3)
	defer releaseGradientTable(gradTable)
	grad := gradTable[:]

	line := make([]int, width*comps)
	prevLine := make([]int, width*comps)
	var prevFirstPrev, prevPrevFirst [comps]int
	rowSamples := width * comps
	rowBytes := rowSamples * bytesPerSample
	sampleStride := comps * bytesPerSample

	for y := 0; y < height; y++ {
		scanner.ResetLine()
		outRow := y * rowBytes
		// The neighbour arrays are fully assigned before they are read, so they
		// are declared once per row instead of being zeroed on every sample.
		var ra, rb, rc, rd [comps]int
		var qs [comps]int
		x := 0
		for x < width {
			p := x * comps
			if x == 0 {
				ra[0], ra[1], ra[2] = prevFirstPrev[0], prevFirstPrev[1], prevFirstPrev[2]
				rc[0], rc[1], rc[2] = prevPrevFirst[0], prevPrevFirst[1], prevPrevFirst[2]
			} else {
				q := p - comps
				ra[0], ra[1], ra[2] = line[q], line[q+1], line[q+2]
				rc[0], rc[1], rc[2] = prevLine[q], prevLine[q+1], prevLine[q+2]
			}
			rb[0], rb[1], rb[2] = prevLine[p], prevLine[p+1], prevLine[p+2]
			if x < width-1 {
				n := p + comps
				rd[0], rd[1], rd[2] = prevLine[n], prevLine[n+1], prevLine[n+2]
			} else {
				rd[0], rd[1], rd[2] = rb[0], rb[1], rb[2]
			}

			for c := 0; c < comps; c++ {
				q1 := int(grad[(rd[c]-rb[c]+gradOffset)&gradientTableMask])
				q2 := int(grad[(rb[c]-rc[c]+gradOffset)&gradientTableMask])
				q3 := int(grad[(rc[c]-ra[c]+gradOffset)&gradientTableMask])
				qs[c] = (q1*9+q2)*9 + q3
			}

			if qs[0] == 0 && qs[1] == 0 && qs[2] == 0 {
				remaining := width - x
				storeCache(gr, cache, valid, bitCount)
				runLength, err := scanner.DecodeRunLength(gr, remaining)
				cache, valid, bitCount = loadCache(gr)
				if err != nil {
					return err
				}
				idx := p
				oidx := outRow + p*bytesPerSample
				if bytesPerSample == 1 {
					r0, r1, r2 := byte(ra[0]), byte(ra[1]), byte(ra[2])
					for i := 0; i < runLength; i++ {
						line[idx] = ra[0]
						line[idx+1] = ra[1]
						line[idx+2] = ra[2]
						out[oidx] = r0
						out[oidx+1] = r1
						out[oidx+2] = r2
						idx += comps
						oidx += sampleStride
					}
				} else {
					for i := 0; i < runLength; i++ {
						line[idx] = ra[0]
						line[idx+1] = ra[1]
						line[idx+2] = ra[2]
						binary.LittleEndian.PutUint16(out[oidx:], uint16(ra[0]))
						binary.LittleEndian.PutUint16(out[oidx+2:], uint16(ra[1]))
						binary.LittleEndian.PutUint16(out[oidx+4:], uint16(ra[2]))
						idx += comps
						oidx += sampleStride
					}
				}
				if runLength == remaining {
					// The run covers the rest of the line: no interruption sample.
					x += runLength
					continue
				}
				interrupt := x + runLength
				jp := interrupt * comps
				for c := 0; c < comps; c++ {
					var left int
					if interrupt == 0 {
						left = prevFirstPrev[c]
					} else {
						left = line[jp-comps+c]
					}
					above := prevLine[jp+c]
					storeCache(gr, cache, valid, bitCount)
					errorValue, err := scanner.DecodeRunInterruption(gr, scanner.RunModeContexts[0])
					cache, valid, bitCount = loadCache(gr)
					if err != nil {
						return err
					}
					reconstructed := traits.ComputeReconstructedSample(above, errorValue*signInt(above-left))
					line[jp+c] = reconstructed
					oi := outRow + (jp+c)*bytesPerSample
					if bytesPerSample == 1 {
						out[oi] = byte(reconstructed)
					} else {
						binary.LittleEndian.PutUint16(out[oi:], uint16(reconstructed))
					}
				}
				scanner.DecRunIndex()
				x = interrupt + 1
				continue
			}

			for c := 0; c < comps; c++ {
				ctxQS := qs[c]
				sign := ctxQS >> 63
				contextIdx := (sign ^ ctxQS) - sign
				ctx := &contexts[contextIdx]
				a, b, n, bias := int(ctx.A), int(ctx.B), int(ctx.N), int(ctx.C)

				// Smallest k with n<<k >= a; the cached value only moves a step
				// at a time, so adjusting it beats recomputing the ratio.
				k := bits.Len32(uint32(a)) - bits.Len32(uint32(n))
				if k < 0 {
					k = 0
				} else if (n << (uint(k) & 63)) < a {
					k++
				}
				if k > 16 {
					k = 16
				}

				correction := (sign ^ bias) - sign
				predicted := min(max(ra[c]+rb[c]-rc[c], min(ra[c], rb[c])), max(ra[c], rb[c]))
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
						line[p+c] = reconstructed
						oi := outRow + (p+c)*bytesPerSample
						if bytesPerSample == 1 {
							out[oi] = byte(reconstructed)
						} else {
							binary.LittleEndian.PutUint16(out[oi:], uint16(reconstructed))
						}
						continue
					}
				}

				// Inline the common symbol read: the unary prefix ends inside
				// the cache and the escape code is out of reach.
				var mappedError int
				var err error
				escapeLimit := limit - (qbpp + 1)
				if valid > 0 {
					zeros := bits.LeadingZeros64(cache)
					if zeros < int(valid) && zeros < escapeLimit {
						shift := uint(zeros + 1)
						cache <<= shift & 63
						valid -= int32(shift)
						bitCount += int64(shift)
						if k == 0 {
							mappedError = zeros
						} else if valid >= int32(k) {
							mappedError = zeros<<(uint(k)&63) | int(uint32(cache>>(uint(cacheTBitCount-k)&63)))
							cache <<= uint(k) & 63
							valid -= int32(k)
							bitCount += int64(k)
						} else {
							storeCache(gr, cache, valid, bitCount)
							remainder, bitErr := gr.ReadBits(k)
							cache, valid, bitCount = loadCache(gr)
							if bitErr != nil {
								return fmt.Errorf("decode regular at x=%d y=%d comp=%d (bits=%d): %w", x, y, c, bitCount, bitErr)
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
					return fmt.Errorf("decode regular at x=%d y=%d comp=%d (bits=%d): %w", x, y, c, bitCount, err)
				}

				// Branchless unmap: the low bit is the sign.
				errorValue := (mappedError >> 1) ^ -(mappedError & 1)
				if k == 0 && near == 0 {
					errorValue ^= (2*b + n - 1) >> 63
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
					if bias > -128 {
						bias--
					}
				} else if b > 0 {
					b -= n
					if b > 0 {
						b = 0
					}
					if bias < 127 {
						bias++
					}
				}
				ctx.A, ctx.B, ctx.N, ctx.C = int32(a), int32(b), int32(n), int32(bias)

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
				line[p+c] = reconstructed
				oi := outRow + (p+c)*bytesPerSample
				if bytesPerSample == 1 {
					out[oi] = byte(reconstructed)
				} else {
					binary.LittleEndian.PutUint16(out[oi:], uint16(reconstructed))
				}
			}
			x++
		}

		line, prevLine = prevLine, line
		prevPrevFirst = prevFirstPrev
		prevFirstPrev = [comps]int{prevLine[0], prevLine[1], prevLine[2]}
	}
	storeCache(gr, cache, valid, bitCount)
	return nil
}
