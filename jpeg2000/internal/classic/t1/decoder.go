package t1

import (
	"fmt"

	"github.com/cocosip/go-dicom-codecs/jpeg2000/internal/classic/mqc"
	"github.com/cocosip/go-dicom-codecs/jpeg2000/internal/planepool"
)

// Decoder implements EBCOT Tier-1 decoding
// Reference: ISO/IEC 15444-1:2019 Annex D
type Decoder struct {
	// Code-block dimensions
	width  int
	height int

	// Wavelet coefficients, stored stripe-major: the four rows of a column are
	// adjacent, so a pass walks a column of a stripe as one run of samples.
	data []int32

	// State flags, one 64-bit word per column and stripe of four rows, with the
	// sixteen bits of each row in its own field. A pass tests a whole column
	// through one word instead of four.
	flags []uint64

	// MQ decoder
	mqc *mqc.MQDecoder

	// Current bit-plane being decoded
	bitplane int

	// Subband orientation (0=LL, 1=HL, 2=LH, 3=HH)
	orientation int

	// Decoding parameters
	roishift               int  // ROI shift value
	cblkstyle              int  // Code-block style flags
	resetctx               bool // Reset context on each pass
	termall                bool // Terminate all passes
	segmentation           bool // Use segmentation symbols
	reconstruction bool // Use OpenJPEG T1 decode reconstruction centers
}

// NewT1Decoder creates a new Tier-1 decoder
func NewT1Decoder(width, height int, cblkstyle int) *Decoder {
	t1 := &Decoder{width: width, height: height}
	t1.data = make([]int32, t1.dataSize())
	t1.flags = make([]uint64, t1.flagSize())

	// Parse code-block style flags
	// Reference: ISO/IEC 15444-1:2019 Table A.18
	t1.cblkstyle = cblkstyle
	t1.resetctx = (cblkstyle & CblkStyleReset) != 0
	t1.termall = (cblkstyle & CblkStyleTermAll) != 0
	t1.segmentation = (cblkstyle & CblkStyleSegsym) != 0

	return t1
}

// SetOrientation sets the subband orientation for zero coding context lookup.
func (t1 *Decoder) SetOrientation(orient int) {
	t1.orientation = orient
}

// Reset prepares the decoder for another code block. The coefficient and flag
// buffers only grow, so decoding a tile's blocks reuses one allocation instead
// of a fresh padded block per code block.
func (t1 *Decoder) Reset(width, height int) {
	t1.width = width
	t1.height = height
	n := t1.dataSize()
	if cap(t1.data) >= n {
		t1.data = t1.data[:n]
		clear(t1.data)
	} else {
		t1.data = make([]int32, n)
	}
	m := t1.flagSize()
	if cap(t1.flags) >= m {
		t1.flags = t1.flags[:m]
		clear(t1.flags)
	} else {
		t1.flags = make([]uint64, m)
	}
}

// SetOpenJPEGReconstruction switches decoded coefficient reconstruction to
// OpenJPEG's one-plus-half / poshalf rules.
func (t1 *Decoder) SetReconstruction(enabled bool) {
	t1.reconstruction = enabled
}

// DecodeWithBitplane decodes a code-block starting from a specific bitplane
// This is used when the max bitplane is known (e.g., from packet header in T2)
func (t1 *Decoder) DecodeWithBitplane(data []byte, numPasses int, maxBitplane int, roishift int) error {
	return t1.DecodeWithOptions(data, numPasses, maxBitplane, roishift, false)
}

// DecodeLayered decodes a code-block encoded with TERMALL mode
// In TERMALL mode, each pass is independently terminated and requires MQC state reset
// passLengths[i] indicates the cumulative byte position after pass i (not used for now)
// This method assumes TERMALL mode is enabled
func (t1 *Decoder) DecodeLayered(data []byte, passLengths []int, maxBitplane int, roishift int) error {
	// By default: TERMALL mode with contexts preserved (not reset)
	// This matches OpenJPEG's behavior for TERMALL without RESET flag
	return t1.DecodeLayeredWithMode(data, passLengths, maxBitplane, roishift, true, false)
}

// DecodeLayeredWithMode decodes a code-block with optional TERMALL mode
// lossless parameter controls whether to reset MQ contexts between passes
func (t1 *Decoder) DecodeLayeredWithMode(data []byte, passLengths []int, maxBitplane int, roishift int, useTERMALL bool, lossless bool) error {

	if len(data) == 0 {
		return fmt.Errorf("empty code-block data")
	}
	if len(passLengths) == 0 {
		return fmt.Errorf("no pass lengths provided")
	}

	// 对于不启用 TERMALL 的情况，直接复用标准路径以保持行为一致
	if !useTERMALL {
		return t1.DecodeWithOptions(data, len(passLengths), maxBitplane, roishift, false)
	}

	// TERMALL mode: decode pass-by-pass using passLengths to slice data
	// Match encoder behavior:
	// - By default: PRESERVE contexts across passes (TERMALL without RESET flag)
	// - With RESET flag (lossless=true): reset contexts after each pass
	// Note: In TERMALL mode, each pass is flushed independently, so we need
	// to create a new MQC decoder for each pass's data, but contexts are preserved
	t1.roishift = roishift
	numPasses := len(passLengths)

	passIdx := 0
	prevEnd := 0

	// Track previous contexts for TERMALL mode (MQ only)
	var prevContexts []uint8
	resetContexts := lossless || (t1.cblkstyle&CblkStyleReset) != 0
	passType := 2

	for t1.bitplane = maxBitplane; t1.bitplane >= 0 && passIdx < numPasses; {
		startBitplane := passType == 0 || (passType == 2 && passIdx == 0)
		if startBitplane {
			// Clear VISIT flags at start of each bitplane
			t1.clearVisitFlags()

			if t1.roishift > 0 && t1.bitplane >= t1.roishift {
				passType = 0
				t1.bitplane--
				continue
			}
		}

		raw := isLazyRawPass(t1.bitplane, maxBitplane, passType, t1.cblkstyle)
		currentEnd := passLengths[passIdx]
		if currentEnd < prevEnd || currentEnd > len(data) {
			return fmt.Errorf("invalid pass length at pass %d: %d (prevEnd=%d, dataLen=%d)", passIdx, currentEnd, prevEnd, len(data))
		}
		passData := data[prevEnd:currentEnd]

		// TERMALL mode: each pass is flushed independently by encoder
		// RAW passes use bypass decoding; MQ passes may preserve contexts.
		if raw {
			t1.mqc = mqc.NewRawDecoder(passData)
		} else if passIdx == 0 || resetContexts {
			t1.mqc = mqc.NewMQDecoder(passData, NUMCONTEXTS)
			t1.mqc.SetContextState(CTXUNI, 46)
			t1.mqc.SetContextState(CTXRL, 3)
			t1.mqc.SetContextState(CTXZCSTART, 4)
		} else {
			t1.mqc = mqc.NewMQDecoderWithContexts(passData, prevContexts)
		}

		prevEnd = currentEnd

		switch passType {
		case 0:
			t1.decodeSigPropPass(raw)
		case 1:
			t1.decodeMagRefPass(raw)
		case 2:
			t1.decodeCleanupPass()
			if t1.segmentation {
				for i := 0; i < 4; i++ {
					t1.mqc.Decode(CTXUNI)
				}
			}
		}

		// Save contexts for next pass
		if !raw && !resetContexts {
			prevContexts = t1.mqc.GetContexts()
		}

		passIdx++
		if passType == 2 {
			passType = 0
			t1.bitplane--
		} else {
			passType++
		}
	}

	return nil
}

// DecodeWithOptions decodes a code-block with optional TERMALL mode support
// If useTERMALL is true, the decoder resets MQC state after each pass
// If useTERMALL is false, use the decoder's termall flag from code block style
func (t1 *Decoder) DecodeWithOptions(data []byte, numPasses int, maxBitplane int, roishift int, useTERMALL bool) error {
	// If useTERMALL parameter is false, use the decoder's own termall flag
	if !useTERMALL {
		useTERMALL = t1.termall
	}
	if len(data) == 0 {
		return fmt.Errorf("empty code-block data")
	}

	t1.roishift = roishift

	// Initialize MQ decoder with OpenJPEG default context states
	t1.mqc = mqc.NewMQDecoder(data, NUMCONTEXTS)
	t1.mqc.SetContextState(CTXUNI, 46)
	t1.mqc.SetContextState(CTXRL, 3)
	t1.mqc.SetContextState(CTXZCSTART, 4)

	// Decode passes using OpenJPEG sequencing.
	passIdx := 0
	passType := 2
	for t1.bitplane = maxBitplane; t1.bitplane >= 0 && passIdx < numPasses; {
		startBitplane := passType == 0 || (passType == 2 && passIdx == 0)
		if startBitplane {
			// Clear VISIT flags at start of each bitplane
			t1.clearVisitFlags()

			// Check if this bit-plane needs decoding
			if t1.roishift > 0 && t1.bitplane >= t1.roishift {
				passType = 0
				t1.bitplane--
				continue
			}
		}

		raw := isLazyRawPass(t1.bitplane, maxBitplane, passType, t1.cblkstyle)
		switch passType {
		case 0:
			t1.decodeSigPropPass(raw)
		case 1:
			t1.decodeMagRefPass(raw)
		case 2:
			t1.decodeCleanupPass()
			if t1.segmentation {
				for i := 0; i < 4; i++ {
					t1.mqc.Decode(CTXUNI)
				}
			}
		}
		passIdx++

		// In TERMALL mode, reinitialize MQC decoder state and reset contexts after each pass
		// But only if there are more passes to decode
		if useTERMALL && passIdx < numPasses {
			t1.mqc.ReinitAfterTermination()
			t1.mqc.ResetContexts()
			t1.mqc.SetContextState(CTXUNI, 46)
			t1.mqc.SetContextState(CTXRL, 3)
			t1.mqc.SetContextState(CTXZCSTART, 4)
		}

		// Reset context if required
		if t1.resetctx && passIdx < numPasses && !raw {
			t1.mqc.ResetContexts()
			t1.mqc.SetContextState(CTXUNI, 46)
			t1.mqc.SetContextState(CTXRL, 3)
			t1.mqc.SetContextState(CTXZCSTART, 4)
		}

		if passType == 2 {
			passType = 0
			t1.bitplane--
		} else {
			passType++
		}
	}

	return nil
}

// Decode decodes a code-block
// This estimates the starting bitplane from numPasses
//
// Performance notes:
// - Most computationally intensive part of JPEG 2000 decoding
// - Processes coefficients bit-plane by bit-plane (MSB to LSB)
// - First bit-plane starts with Cleanup, then SPP/MRP/CP for remaining bit-planes
// - Context modeling using 8-neighbor flags (cached for speed)
// - MQ decoding is the inner loop bottleneck
// - Typical workload: 32x32 block = 1024 coefficients × 12-16 bit-planes
// - Optimization opportunities: vectorization, parallel code-blocks
func (t1 *Decoder) Decode(data []byte, numPasses int, roishift int) error {
	if len(data) == 0 {
		return fmt.Errorf("empty code-block data")
	}

	t1.roishift = roishift

	// Initialize MQ decoder with OpenJPEG default context states
	t1.mqc = mqc.NewMQDecoder(data, NUMCONTEXTS)
	t1.mqc.SetContextState(CTXUNI, 46)
	t1.mqc.SetContextState(CTXRL, 3)
	t1.mqc.SetContextState(CTXZCSTART, 4)

	// Determine starting bit-plane from number of passes
	// OpenJPEG sequencing: numBitplanes = (numPasses + 2) / 3
	numBitplanes := (numPasses + 2) / 3

	// Start from the highest bit-plane that was encoded
	// In a full implementation, this would come from the packet header
	// For now, estimate based on number of passes
	startBitplane := numBitplanes - 1
	// DEBUG removed

	// Decode passes using OpenJPEG sequencing.
	passIdx := 0
	passType := 2
	for t1.bitplane = startBitplane; t1.bitplane >= 0 && passIdx < numPasses; {
		startBitplanePass := passType == 0 || (passType == 2 && passIdx == 0)
		if startBitplanePass {
			// Clear VISIT flags at start of each bitplane
			t1.clearVisitFlags()

			// Check if this bit-plane needs decoding
			if t1.roishift > 0 && t1.bitplane >= t1.roishift {
				passType = 0
				t1.bitplane--
				continue
			}
		}

		raw := isLazyRawPass(t1.bitplane, startBitplane, passType, t1.cblkstyle)
		switch passType {
		case 0:
			t1.decodeSigPropPass(raw)
		case 1:
			t1.decodeMagRefPass(raw)
		case 2:
			t1.decodeCleanupPass()
			if t1.segmentation {
				for i := 0; i < 4; i++ {
					t1.mqc.Decode(CTXUNI)
				}
			}
		}
		passIdx++

		// Reset context if required
		if t1.resetctx && passIdx < numPasses && !raw {
			t1.mqc.ResetContexts()
			t1.mqc.SetContextState(CTXUNI, 46)
			t1.mqc.SetContextState(CTXRL, 3)
			t1.mqc.SetContextState(CTXZCSTART, 4)
		}

		if passType == 2 {
			passType = 0
			t1.bitplane--
		} else {
			passType++
		}
	}

	return nil
}

// GetData returns the decoded coefficients (without padding)
// Note: Does NOT apply T1_NMSEDEC_FRACBITS inverse scaling - that should be done by the caller (tile decoder)
func (t1 *Decoder) GetData() []int32 {
	width, height := t1.width, t1.height
	result := planepool.AcquireBlock(width * height)
	rowSamples := t1.dataStride()
	for s := 0; s < t1.stripeCount(); s++ {
		rows := height - s<<2
		if rows > 4 {
			rows = 4
		}
		base := s * rowSamples
		for r := 0; r < rows; r++ {
			dst := result[(s<<2+r)*width:]
			for x := 0; x < width; x++ {
				dst[x] = t1.data[base+x<<2+r]
			}
		}
	}
	return result
}

// decodeSigPropPass decodes the Significance Propagation Pass
// This pass encodes coefficients that:
// - Are not yet significant
// - Have at least one significant neighbor
func (t1 *Decoder) decodeSigPropPass(raw bool) {
	flagStride := t1.width + 2
	rowSamples := t1.dataStride()
	width, height := t1.width, t1.height
	stripes := t1.stripeCount()
	orientation := t1.orientation
	bitplane := t1.bitplane
	// The flag and data arrays stay in locals: the loop touches them for every
	// coefficient and a field load would add two words of pointer chasing each
	// time.
	flags := t1.flags
	data := t1.data
	mqc := t1.mqc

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
				word := flags[fi]
				shift := uint(flagFieldBits * r)
				f := uint32(word>>shift) & flagFieldMask32
				// Skip already-significant coefficients and ones without a
				// significant neighbour.
				if f&T1Sig != 0 || f&T1SigNeighbors == 0 {
					continue
				}

				var bit int
				ctx := getZeroCodingContext(f, orientation)
				if raw {
					bit = mqc.RawDecode()
				} else {
					bit = mqc.Decode(int(ctx))
				}

				// Mark as visited in SPP regardless of significance result
				// (OpenJPEG PI flag behavior).
				out := f | T1Visit
				if bit != 0 {
					// Coefficient becomes significant; decode the sign bit.
					var sign int
					if raw {
						sign = mqc.RawDecode()
					} else {
						signCtx, signPred := getSignContexts(f)
						sign = mqc.Decode(int(signCtx)) ^ signPred
					}
					if sign != 0 {
						out |= T1Sign
					}
					data[d+r] = t1.reconstructSignificantValue(bitplane, sign)
					out |= T1Sig
					flags[fi] = (word &^ (flagFieldMask64 << shift)) | uint64(out)<<shift
					t1.updateNeighborFlags(x, s<<2+r)
				} else {
					flags[fi] = (word &^ (flagFieldMask64 << shift)) | uint64(out)<<shift
				}
			}
		}
	}
}

// decodeMagRefPass decodes the Magnitude Refinement Pass
// This pass refines coefficients that are already significant
func (t1 *Decoder) decodeMagRefPass(raw bool) {
	flagStride := t1.width + 2
	rowSamples := t1.dataStride()
	width, height := t1.width, t1.height
	stripes := t1.stripeCount()
	bitplane := t1.bitplane
	flags := t1.flags
	data := t1.data
	mqc := t1.mqc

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
				word := flags[fi]
				shift := uint(flagFieldBits * r)
				f := uint32(word>>shift) & flagFieldMask32
				// Only refine significant coefficients not visited in this
				// bit-plane.
				if f&T1Sig == 0 || f&T1Visit != 0 {
					continue
				}

				var bit int
				ctx := getMagRefinementContext(f)
				if raw {
					bit = mqc.RawDecode()
				} else {
					bit = mqc.Decode(int(ctx))
				}

				data[d+r] = t1.refineReconstructedValue(data[d+r], bitplane, bit)
				// Mark as refined (OpenJPEG MU flag behavior).
				flags[fi] = (word &^ (flagFieldMask64 << shift)) | uint64(f|T1Refine)<<shift
			}
		}
	}
}

// cleanupRunMask selects the flag bits that stop a column from using run-length
// coding, replicated into all four row fields of a column word.
const cleanupRunMask = uint64(T1Visit|T1Sig|T1SigNeighbors) * 0x0001000100010001

// decodeCleanupPass decodes the Cleanup Pass
// IMPORTANT: Process in VERTICAL order (column-first) with 4-row groups for RL decoding
// This matches OpenJPEG's opj_t1_dec_clnpass() implementation and the encoder
func (t1 *Decoder) decodeCleanupPass() {
	flagStride := t1.width + 2
	rowSamples := t1.dataStride()
	width, height := t1.width, t1.height
	stripes := t1.stripeCount()
	orientation := t1.orientation
	bitplane := t1.bitplane
	flags := t1.flags
	data := t1.data
	mqc := t1.mqc

	// Process in groups of 4 rows (vertical RL decoding)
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
				// Decode the run-length bit.
				if mqc.Decode(CTXRL) == 0 {
					continue // Move to next column
				}

				// At least one is significant, decode which one.
				runlen := mqc.Decode(CTXUNI) << 1
				runlen |= mqc.Decode(CTXUNI)

				// In the RL path the first sample at runlen is implicitly
				// significant.
				partial := true
				for r := runlen; r < 4; r++ {
					word := flags[fi]
					shift := uint(flagFieldBits * r)
					f := uint32(word>>shift) & flagFieldMask32
					out := f &^ T1Visit
					if f&(T1Visit|T1Sig) != 0 {
						flags[fi] = (word &^ (flagFieldMask64 << shift)) | uint64(out)<<shift
						continue
					}

					isSig := 0
					if partial {
						isSig = 1
						partial = false
					} else {
						isSig = mqc.Decode(int(getZeroCodingContext(f, orientation)))
					}

					if isSig != 0 {
						// Decode the sign bit with prediction (OpenJPEG clnpass).
						signCtx, signPred := getSignContexts(f)
						sign := mqc.Decode(int(signCtx)) ^ signPred
						if sign != 0 {
							out |= T1Sign
						}
						data[d+r] = t1.reconstructSignificantValue(bitplane, sign)
						// Cleanup pass does not keep PI/VISIT set.
						out |= T1Sig
						flags[fi] = (word &^ (flagFieldMask64 << shift)) | uint64(out)<<shift
						t1.updateNeighborFlags(x, s<<2+r)
					} else {
						flags[fi] = (word &^ (flagFieldMask64 << shift)) | uint64(out)<<shift
					}
				}

				continue // RL decoding handled this column, move to next
			}

			// Normal processing (not part of RL decoding, or partial row group)
			for r := 0; r < rows; r++ {
				word := flags[fi]
				shift := uint(flagFieldBits * r)
				f := uint32(word>>shift) & flagFieldMask32
				// Match OpenJPEG PI behavior: the cleanup pass clears PI/VISIT
				// after handling a sample.
				out := f &^ T1Visit
				if f&(T1Visit|T1Sig) != 0 {
					flags[fi] = (word &^ (flagFieldMask64 << shift)) | uint64(out)<<shift
					continue
				}

				// Decode significance bit
				bit := mqc.Decode(int(getZeroCodingContext(f, orientation)))
				if bit != 0 {
					// Decode the sign bit with prediction (OpenJPEG clnpass).
					signCtx, signPred := getSignContexts(f)
					sign := mqc.Decode(int(signCtx)) ^ signPred
					if sign != 0 {
						out |= T1Sign
					}
					data[d+r] = t1.reconstructSignificantValue(bitplane, sign)
					// Cleanup pass does not keep PI/VISIT set.
					out |= T1Sig
					flags[fi] = (word &^ (flagFieldMask64 << shift)) | uint64(out)<<shift
					t1.updateNeighborFlags(x, s<<2+r)
				} else {
					flags[fi] = (word &^ (flagFieldMask64 << shift)) | uint64(out)<<shift
				}
			}
		}
	}
}


func reconstructSignificantValue(bitplane int, sign int) int32 {
	one := int32(1) << uint(bitplane)
	half := one >> 1
	val := one | half
	if sign != 0 {
		return -val
	}
	return val
}

func refineReconstructedValue(current int32, bitplane int, bit int) int32 {
	poshalf := (int32(1) << uint(bitplane)) >> 1
	if (bit != 0) != (current < 0) {
		return current + poshalf
	}
	return current - poshalf
}

func (t1 *Decoder) reconstructSignificantValue(bitplane int, sign int) int32 {
	if t1.reconstruction {
		return reconstructSignificantValue(bitplane, sign)
	}
	val := int32(1) << uint(bitplane)
	if sign != 0 {
		return -val
	}
	return val
}

func (t1 *Decoder) refineReconstructedValue(current int32, bitplane int, bit int) int32 {
	if t1.reconstruction {
		return refineReconstructedValue(current, bitplane, bit)
	}
	if bit == 0 {
		return current
	}
	if current >= 0 {
		return current + (int32(1) << uint(bitplane))
	}
	return current - (int32(1) << uint(bitplane))
}

