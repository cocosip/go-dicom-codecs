package t1

import (
	"fmt"
	"math"

	"github.com/cocosip/go-dicom-codecs/jpeg2000/internal/classic/mqc"
)

// Encoder implements EBCOT Tier-1 encoding
// Reference: ISO/IEC 15444-1:2019 Annex D
type Encoder struct {
	// Code-block dimensions
	width  int
	height int

	// Wavelet coefficients, stored stripe-major like the decoder's block: the
	// four rows of a column are adjacent.
	data []int32

	// State flags, one 64-bit word per column and stripe of four rows, with the
	// sixteen bits of each row in their own field.
	flags []uint64

	// MQ encoder
	mqe *mqc.MQEncoder

	// Current bit-plane being encoded
	bitplane int

	// Subband orientation (0=LL, 1=HL, 2=LH, 3=HH)
	orientation int

	// Encoding parameters
	roishift           int  // ROI shift value
	cblkstyle          int  // Code-block style flags
	resetctx           bool // Reset context on each pass
	termall            bool // Terminate all passes
	segmentation       bool // Use segmentation symbols
	nmseDecFracBits    int  // Number of T1_NMSEDEC_FRACBITS already present in data
	distortionWeight   float64
	openJPEGDistortion struct {
		enabled  bool
		mctNorm  float64
		dwtNorm  float64
		stepSize float64
		log2Gain int
	}
}

func isLazyRawPass(bitplane int, maxBitplane int, passType int, cblkstyle int) bool {
	if (cblkstyle & CblkStyleLazy) == 0 {
		return false
	}
	if passType >= 2 {
		return false
	}
	return bitplane < (maxBitplane - 3)
}

func isTerminatingPass(bitplane int, maxBitplane int, passType int, cblkstyle int) bool {
	if passType == 2 && bitplane == 0 {
		return true
	}
	if (cblkstyle & CblkStyleTermAll) != 0 {
		return true
	}
	if (cblkstyle & CblkStyleLazy) != 0 {
		if bitplane == (maxBitplane-3) && passType == 2 {
			return true
		}
		if bitplane < (maxBitplane-3) && passType > 0 {
			return true
		}
	}
	return false
}

// NewT1Encoder creates a new Tier-1 encoder
func NewT1Encoder(width, height int, cblkstyle int) *Encoder {
	t1 := &Encoder{
		width:            width,
		height:           height,
		flags:            make([]uint64, flagSizeOf(width, height)),
		distortionWeight: 1,
	}

	t1.setCodeBlockStyle(cblkstyle)

	return t1
}

// setCodeBlockStyle records the code-block style and the behaviour it selects.
// Reference: ISO/IEC 15444-1 Table A.18
func (t1 *Encoder) setCodeBlockStyle(style int) {
	t1.cblkstyle = style
	t1.resetctx = (style & CblkStyleReset) != 0
	t1.termall = (style & CblkStyleTermAll) != 0
	t1.segmentation = (style & CblkStyleSegsym) != 0
}

// SetOrientation sets the subband orientation for zero coding context lookup.
func (t1 *Encoder) SetOrientation(orient int) {
	t1.orientation = orient
}

// Reset points the encoder at another code block of the same or smaller size.
// The coefficient and flag buffers only grow, so a tile's blocks reuse one
// allocation instead of a fresh block per code block.
func (t1 *Encoder) Reset(width, height int) {
	t1.width = width
	t1.height = height
	t1.setCodeBlockStyle(0)
	// Per-block coding parameters belong to the caller that is about to set
	// them again; a recycled encoder must not carry the previous block's
	// distortion model into the next one.
	t1.orientation = 0
	t1.roishift = 0
	t1.nmseDecFracBits = 0
	t1.distortionWeight = 1
	t1.openJPEGDistortion.enabled = false
	t1.openJPEGDistortion.mctNorm = 0
	t1.openJPEGDistortion.dwtNorm = 0
	t1.openJPEGDistortion.stepSize = 0
	t1.openJPEGDistortion.log2Gain = 0
	t1.loadCoefficients(nil)
}

// loadCoefficients sizes the buffers for the current block, clears them, and
// copies the caller's row-major coefficients into the stripe layout. A nil
// slice only prepares the buffers.
func (t1 *Encoder) loadCoefficients(data []int32) {
	n := dataSizeOf(t1.width, t1.height)
	if cap(t1.data) >= n {
		t1.data = t1.data[:n]
		clear(t1.data)
	} else {
		t1.data = make([]int32, n)
	}
	m := flagSizeOf(t1.width, t1.height)
	if cap(t1.flags) >= m {
		t1.flags = t1.flags[:m]
		clear(t1.flags)
	} else {
		t1.flags = make([]uint64, m)
	}
	if data == nil {
		return
	}
	width, rowSamples := t1.width, t1.dataStride()
	for s := 0; s < t1.stripeCount(); s++ {
		rows := t1.height - s<<2
		if rows > 4 {
			rows = 4
		}
		base := s * rowSamples
		for r := 0; r < rows; r++ {
			src := data[(s<<2+r)*width:]
			for x := 0; x < width; x++ {
				t1.data[base+x<<2+r] = src[x]
			}
		}
	}
}

func (t1 *Encoder) stripeCount() int { return stripeCountOf(t1.height) }
func (t1 *Encoder) dataStride() int  { return dataStrideOf(t1.width) }

// SetNMSEDecFractionalBits records how many OpenJPEG fractional NMSE bits are
// already present in the coefficient data supplied to the encoder.
func (t1 *Encoder) SetNMSEDecFractionalBits(bits int) {
	if bits < 0 {
		bits = 0
	}
	if bits > t1NMSEDecFracBits {
		bits = t1NMSEDecFracBits
	}
	t1.nmseDecFracBits = bits
}

// SetDistortionWeight applies OpenJPEG's weighted MSE scale to per-pass
// nmsedec values before they are used by PCRD layer allocation.
func (t1 *Encoder) SetDistortionWeight(weight float64) {
	if weight <= 0 {
		weight = 1
	}
	t1.distortionWeight = weight
}

// SetOpenJPEGDistortionParameters configures opj_t1_getwmsedec-compatible
// per-pass weighted MSE calculation for irreversible transforms.
func (t1 *Encoder) SetOpenJPEGDistortionParameters(mctNorm, dwtNorm, stepSize float64, log2Gain int) {
	if mctNorm <= 0 {
		mctNorm = 1
	}
	if dwtNorm <= 0 {
		dwtNorm = 1
	}
	if stepSize <= 0 {
		stepSize = 1
	}
	if log2Gain < 0 {
		log2Gain = 0
	}
	t1.openJPEGDistortion.enabled = true
	t1.openJPEGDistortion.mctNorm = mctNorm
	t1.openJPEGDistortion.dwtNorm = dwtNorm
	t1.openJPEGDistortion.stepSize = stepSize
	t1.openJPEGDistortion.log2Gain = log2Gain
}

// Encode encodes a code-block
//
// Performance notes:
// - Most computationally intensive part of JPEG 2000 encoding
// - Processes coefficients bit-plane by bit-plane (MSB to LSB)
// - First bit-plane starts with Cleanup, then SPP/MRP/CP for remaining bit-planes
// - Context modeling using 8-neighbor flags (cached for speed)
// - MQ encoding is the inner loop bottleneck
// - Typical workload: 32x32 block = 1024 coefficients × 12-16 bit-planes
func (t1 *Encoder) Encode(data []int32, numPasses int, roishift int) ([]byte, error) {
	if len(data) != t1.width*t1.height {
		return nil, fmt.Errorf("data size mismatch: expected %d, got %d",
			t1.width*t1.height, len(data))
	}

	t1.roishift = roishift

	t1.loadCoefficients(data)

	// Determine maximum bit-plane
	maxBitplane := t1.findMaxBitplane()

	if maxBitplane < 0 {
		// Preserve the single-layer encoder's established empty-block stream.
		t1.mqe = mqc.NewMQEncoder(NUMCONTEXTS)
		return t1.mqe.Flush(), nil
	}
	if maxBitplane < t1.nmseDecFracBits {
		// OpenJPEG stores T1 coefficients with NMSEDEC fractional bits. A block
		// with no magnitude bit above that scale has numbps == 0 and no passes.
		return []byte{}, nil
	}

	// Initialize MQ encoder with OpenJPEG default context states
	t1.mqe = mqc.NewMQEncoder(NUMCONTEXTS)
	t1.mqe.SetContextState(CTXUNI, 46)
	t1.mqe.SetContextState(CTXRL, 3)
	t1.mqe.SetContextState(CTXZCSTART, 4)

	// Encode passes using OpenJPEG sequencing:
	// - First pass is Cleanup on the highest bit-plane.
	// - Subsequent bit-planes use SPP, MRP, CP.
	passIdx := 0
	passType := 2
	prevTerminated := false
	for t1.bitplane = maxBitplane; t1.bitplane >= t1.nmseDecFracBits && passIdx < numPasses; {
		startBitplane := passType == 0 || (passType == 2 && passIdx == 0)
		if startBitplane {
			// Clear VISIT flags at start of each bitplane.
			clearVisitField(t1.flags)

			// Check if this bit-plane needs encoding
			if t1.roishift > 0 && t1.bitplane >= t1.roishift {
				passType = 0
				t1.bitplane--
				continue
			}
		}

		raw := isLazyRawPass(t1.bitplane, maxBitplane, passType, t1.cblkstyle)
		if prevTerminated {
			if raw {
				t1.mqe.BypassInitEnc()
			} else {
				t1.mqe.RestartInitEnc()
			}
			prevTerminated = false
		}

		switch passType {
		case 0:
			_ = t1.encodeSigPropPass(raw)
		case 1:
			_ = t1.encodeMagRefPass(raw)
		case 2:
			_ = t1.encodeCleanupPass()
			if t1.segmentation {
				t1.mqe.SegmarkEnc()
			}
		}

		terminated := isTerminatingPass(t1.bitplane, maxBitplane, passType, t1.cblkstyle)
		if terminated {
			if raw {
				t1.mqe.BypassFlushEnc((t1.cblkstyle & CblkStylePterm) != 0)
			} else if (t1.cblkstyle & CblkStylePterm) != 0 {
				t1.mqe.ErtermEnc()
			} else {
				t1.mqe.FlushToOutput()
			}
			prevTerminated = true
		}

		if t1.resetctx {
			t1.mqe.ResetContexts()
			t1.mqe.SetContextState(CTXUNI, 46)
			t1.mqe.SetContextState(CTXRL, 3)
			t1.mqe.SetContextState(CTXZCSTART, 4)
		}

		passIdx++
		if passType == 2 {
			passType = 0
			t1.bitplane--
		} else {
			passType++
		}
	}

	// Flush MQ encoder if last pass is not terminated
	var result []byte
	if prevTerminated {
		result = t1.mqe.GetBuffer()
	} else {
		result = t1.mqe.Flush()
	}

	return result, nil
}

// findMaxBitplane finds the maximum bit-plane that contains significant bits
func (t1 *Encoder) findMaxBitplane() int {
	maxAbs := int32(0)

	// Find maximum absolute value
	for _, val := range t1.data {
		if val < 0 {
			if -val > maxAbs {
				maxAbs = -val
			}
		} else {
			if val > maxAbs {
				maxAbs = val
			}
		}
	}

	if maxAbs == 0 {
		return -1 // All zeros
	}

	// Find the highest bit set
	bitplane := 0
	for maxAbs > 0 {
		maxAbs >>= 1
		bitplane++
	}
	return bitplane - 1
}

// encodeSigPropPass encodes the Significance Propagation Pass
// This pass encodes coefficients that:
// - Are not yet significant
// - Have at least one significant neighbor
func (t1 *Encoder) encodeSigPropPass(raw bool) int {
	flagStride := t1.width + 2
	rowSamples := t1.dataStride()
	width, height := t1.width, t1.height
	stripes := t1.stripeCount()
	orientation := t1.orientation
	bitplane := uint(t1.bitplane)
	flags := t1.flags
	data := t1.data
	mqe := t1.mqe
	nmsedec := 0

	// JPEG 2000 passes are stripe-coded: process 4-row groups, then columns, then rows in stripe.
	for s := 0; s < stripes; s++ {
		rows := height - s<<2
		if rows > 4 {
			rows = 4
		}
		fbase := (s+1)*flagStride + 1
		dbase := s * rowSamples
		for x := 0; x < width; x++ {
			fi := fbase + x
			if w := flags[fi]; w&flagSigNbrAll == 0 || w&flagSigAll == flagSigAll {
				// No row of this column has a significant neighbour, or every row
				// is already significant, so the pass has nothing to code here.
				continue
			}
			d := dbase + x<<2
			for r := 0; r < rows; r++ {
				f := flagFieldOf(flags[fi], r)
				// Skip already-significant coefficients and ones without a
				// significant neighbour.
				if f&T1Sig != 0 || f&T1SigNeighbors == 0 {
					continue
				}

				// Check if coefficient is significant at this bit-plane
				absVal := data[d+r]
				if absVal < 0 {
					absVal = -absVal
				}
				isSig := (absVal >> bitplane) & 1

				// Encode significance bit
				ctx := getZeroCodingContext(f, orientation)
				if raw {
					mqe.BypassEncode(int(isSig))
				} else {
					mqe.Encode(int(isSig), int(ctx))
				}

				// Mark as visited in SPP regardless of significance result
				// (OpenJPEG PI flag behavior).
				out := f | T1Visit
				if isSig != 0 {
					nmsedec += t1.getNMSEDecSig(absVal)

					// Coefficient becomes significant; encode the sign bit with
					// prediction.
					signBit := 0
					if data[d+r] < 0 {
						signBit = 1
						out |= T1Sign
					}

					if raw {
						mqe.BypassEncode(signBit)
					} else {
						signCtx, signPred := getSignContexts(f)
						mqe.Encode(signBit^signPred, int(signCtx))
					}

					// Mark as significant (VISIT already set for this SPP sample).
					out |= T1Sig
					setFlagField(flags, fi, r, out)
					markSignificantNeighbours(flags, width, x, s<<2+r)
				} else {
					setFlagField(flags, fi, r, out)
				}
				// Note: Do not clear VISIT here - it prevents MRP from re-processing
			}
		}
	}

	return nmsedec
}

// encodeMagRefPass encodes the Magnitude Refinement Pass
// This pass refines coefficients that are already significant
func (t1 *Encoder) encodeMagRefPass(raw bool) int {
	flagStride := t1.width + 2
	rowSamples := t1.dataStride()
	width, height := t1.width, t1.height
	stripes := t1.stripeCount()
	bitplane := uint(t1.bitplane)
	flags := t1.flags
	data := t1.data
	mqe := t1.mqe
	nmsedec := 0

	// JPEG 2000 passes are stripe-coded: process 4-row groups, then columns, then rows in stripe.
	for s := 0; s < stripes; s++ {
		rows := height - s<<2
		if rows > 4 {
			rows = 4
		}
		fbase := (s+1)*flagStride + 1
		dbase := s * rowSamples
		for x := 0; x < width; x++ {
			fi := fbase + x
			if w := flags[fi]; w&flagSigAll == 0 || w&flagVisitAll == flagVisitAll {
				// Nothing significant, or every row already visited this bit-plane.
				continue
			}
			d := dbase + x<<2
			for r := 0; r < rows; r++ {
				f := flagFieldOf(flags[fi], r)
				// Only refine significant coefficients not visited in this
				// bit-plane.
				if f&T1Sig == 0 || f&T1Visit != 0 {
					continue
				}

				// Get refinement bit at current bit-plane
				absVal := data[d+r]
				if absVal < 0 {
					absVal = -absVal
				}
				refBit := (absVal >> bitplane) & 1

				// Encode refinement bit
				ctx := getMagRefinementContext(f)
				nmsedec += t1.getNMSEDecRef(absVal)
				if raw {
					mqe.BypassEncode(int(refBit))
				} else {
					mqe.Encode(int(refBit), int(ctx))
				}

				// Mark as refined (OpenJPEG MU flag behavior).
				setFlagField(flags, fi, r, f|T1Refine)
			}
		}
	}

	return nmsedec
}

// encodeCleanupPass encodes the Cleanup Pass
// This pass encodes all remaining coefficients not encoded in previous passes
// IMPORTANT: Process in VERTICAL order (column-first) with 4-row groups for RL encoding
// This matches OpenJPEG's opj_t1_enc_clnpass() implementation
func (t1 *Encoder) encodeCleanupPass() int {
	flagStride := t1.width + 2
	rowSamples := t1.dataStride()
	width, height := t1.width, t1.height
	stripes := t1.stripeCount()
	orientation := t1.orientation
	bitplane := uint(t1.bitplane)
	flags := t1.flags
	data := t1.data
	nmsedec := 0

	// Process in groups of 4 rows (vertical RL encoding)
	for s := 0; s < stripes; s++ {
		rows := height - s<<2
		if rows > 4 {
			rows = 4
		}
		full := rows == 4
		fbase := (s+1)*flagStride + 1
		dbase := s * rowSamples
		for x := 0; x < width; x++ {
			fi := fbase + x
			if w := flags[fi]; w&flagVisitOrSig == flagVisitOrSig {
				// Every row is either already coded this bit-plane or already
				// significant, so only run-length coding could have work left.
				continue
			}
			d := dbase + x<<2

			// Run-length coding needs all four rows unseen and without a
			// significant neighbour, which one masked test of the column word
			// answers.
			if full && flags[fi]&cleanupRunMask == 0 {
				// Position (0-3) of the first significant coefficient of the run.
				rlSigPos := -1
				for r := 0; r < 4 && rlSigPos == -1; r++ {
					absVal := data[d+r]
					if absVal < 0 {
						absVal = -absVal
					}
					if (absVal>>bitplane)&1 != 0 {
						rlSigPos = r
					}
				}

				// Encode run-length bit (0 = all insignificant, 1 = at least one significant)
				rlBit := 0
				if rlSigPos >= 0 {
					rlBit = 1
				}
				t1.mqe.Encode(rlBit, CTXRL)

				if rlBit == 0 {
					continue // Move to next column
				}

				// Encode runlen index with uniform context
				t1.mqe.Encode((rlSigPos>>1)&1, CTXUNI)
				t1.mqe.Encode(rlSigPos&1, CTXUNI)

				// In RL path, the first sample at runlen is implicitly significant
				partial := true
				for r := rlSigPos; r < 4; r++ {
					f := flagFieldOf(flags[fi], r)

					if f&(T1Visit|T1Sig) != 0 {
						setFlagField(flags, fi, r, f&^T1Visit)
						continue
					}

					isSig := 0
					if partial {
						isSig = 1
						partial = false
					} else {
						absVal := data[d+r]
						if absVal < 0 {
							absVal = -absVal
						}
						isSig = int((absVal >> bitplane) & 1)

						// Encode significance bit
						ctx := getZeroCodingContext(f, orientation)
						t1.mqe.Encode(isSig, int(ctx))
					}

					out := f &^ T1Visit
					if isSig != 0 {
						absVal := data[d+r]
						if absVal < 0 {
							absVal = -absVal
						}
						nmsedec += t1.getNMSEDecSig(absVal)

						// Encode sign bit with prediction (same as OpenJPEG clnpass)
						signBit := 0
						if data[d+r] < 0 {
							signBit = 1
							out |= T1Sign
						}
						signCtx, signPred := getSignContexts(f)
						t1.mqe.Encode(signBit^signPred, int(signCtx))

						// Mark as significant. Cleanup pass does not keep PI/VISIT set.
						out |= T1Sig
						setFlagField(flags, fi, r, out)
						markSignificantNeighbours(flags, width, x, s<<2+r)
					} else {
						setFlagField(flags, fi, r, out)
					}
				}

				continue // RL encoding handled this column, move to next
			}

			// Normal processing (not part of RL encoding, or partial row group)
			for r := 0; r < rows; r++ {
				f := flagFieldOf(flags[fi], r)

				if f&(T1Visit|T1Sig) != 0 {
					setFlagField(flags, fi, r, f&^T1Visit)
					continue
				}

				// Check if coefficient is significant at this bit-plane
				absVal := data[d+r]
				if absVal < 0 {
					absVal = -absVal
				}
				isSig := int((absVal >> bitplane) & 1)

				// Encode significance bit
				ctx := getZeroCodingContext(f, orientation)
				t1.mqe.Encode(isSig, int(ctx))

				out := f &^ T1Visit
				if isSig != 0 {
					nmsedec += t1.getNMSEDecSig(absVal)

					// Encode sign bit with prediction (same as OpenJPEG clnpass)
					signBit := 0
					if data[d+r] < 0 {
						signBit = 1
						out |= T1Sign
					}
					signCtx, signPred := getSignContexts(f)
					t1.mqe.Encode(signBit^signPred, int(signCtx))

					// Mark as significant. Cleanup pass does not keep PI/VISIT set.
					out |= T1Sig
					setFlagField(flags, fi, r, out)
					markSignificantNeighbours(flags, width, x, s<<2+r)
				} else {
					setFlagField(flags, fi, r, out)
				}
			}
		}
	}

	return nmsedec
}


// ComputeDistortion computes the distortion for rate-distortion optimization
// This is a simplified version - full implementation would use MSE reduction tables
func (t1 *Encoder) ComputeDistortion() float64 {
	distortion := 0.0

	paddedWidth := t1.width + 2
	for y := 0; y < t1.height; y++ {
		for x := 0; x < t1.width; x++ {
			idx := (y+1)*paddedWidth + (x + 1)

			// Compute quantization error
			// For now, use simple MSE calculation
			// Full implementation would use pre-computed tables
			val := float64(t1.data[idx])
			distortion += val * val
		}
	}

	return distortion
}

// GetRate returns the current encoding rate (in bytes)
func (t1 *Encoder) GetRate() int {
	if t1.mqe == nil {
		return 0
	}
	// This is an approximation - actual rate would need to flush and measure
	return 0 // Placeholder
}

// SetQuantization applies quantization to the coefficients
// This modifies the input data by quantizing based on step size
func SetQuantization(data []int32, stepSize float64) {
	if stepSize <= 0 {
		return
	}

	invStepSize := 1.0 / stepSize
	for i := range data {
		// Quantize: val = sign(val) * floor(abs(val) / stepSize)
		val := float64(data[i])
		if val >= 0 {
			data[i] = int32(math.Floor(val * invStepSize))
		} else {
			data[i] = -int32(math.Floor(-val * invStepSize))
		}
	}
}
