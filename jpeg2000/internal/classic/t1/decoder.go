package t1

import (
	"fmt"
	"math/bits"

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
	reconstruction bool // Use reference T1 decode reconstruction centers
}

// NewT1Decoder creates a new Tier-1 decoder
func NewT1Decoder(width, height int, cblkstyle int) *Decoder {
	t1 := &Decoder{width: width, height: height}
	t1.data = make([]int32, decDataSizeOf(width, height))
	t1.flags = make([]uint64, decFlagSizeOf(width, height))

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
	n := decDataSizeOf(width, height)
	if cap(t1.data) >= n {
		t1.data = t1.data[:n]
		clear(t1.data)
	} else {
		t1.data = make([]int32, n)
	}
	m := decFlagSizeOf(width, height)
	if cap(t1.flags) >= m {
		t1.flags = t1.flags[:m]
		clear(t1.flags)
	} else {
		t1.flags = make([]uint64, m)
	}
}

// SetReconstruction switches decoded coefficient reconstruction to
// the reference's one-plus-half / poshalf rules.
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
	// This matches the reference's behavior for TERMALL without RESET flag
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
			// The cleanup pass clears the visited bits of every column it scans.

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

	// Initialize MQ decoder with reference default context states
	t1.mqc = mqc.NewMQDecoder(data, NUMCONTEXTS)
	t1.mqc.SetContextState(CTXUNI, 46)
	t1.mqc.SetContextState(CTXRL, 3)
	t1.mqc.SetContextState(CTXZCSTART, 4)

	// Decode passes using reference sequencing.
	passIdx := 0
	passType := 2
	for t1.bitplane = maxBitplane; t1.bitplane >= 0 && passIdx < numPasses; {
		startBitplane := passType == 0 || (passType == 2 && passIdx == 0)
		if startBitplane {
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

	// Initialize MQ decoder with reference default context states
	t1.mqc = mqc.NewMQDecoder(data, NUMCONTEXTS)
	t1.mqc.SetContextState(CTXUNI, 46)
	t1.mqc.SetContextState(CTXRL, 3)
	t1.mqc.SetContextState(CTXZCSTART, 4)

	// Determine starting bit-plane from number of passes
	// reference sequencing: numBitplanes = (numPasses + 2) / 3
	numBitplanes := (numPasses + 2) / 3

	// Start from the highest bit-plane that was encoded
	// In a full implementation, this would come from the packet header
	// For now, estimate based on number of passes
	startBitplane := numBitplanes - 1
	// DEBUG removed

	// Decode passes using reference sequencing.
	passIdx := 0
	passType := 2
	for t1.bitplane = startBitplane; t1.bitplane >= 0 && passIdx < numPasses; {
		startBitplanePass := passType == 0 || (passType == 2 && passIdx == 0)
		if startBitplanePass {
			// The cleanup pass clears the visited bits of every column it scans.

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
	for s := 0; s < t1.stripeCount(); s++ {
		rows := height - s<<2
		if rows > 4 {
			rows = 4
		}
		base := decColumnBase(width, s, 0)
		for r := 0; r < rows; r++ {
			dst := result[(s<<2+r)*width:]
			for x := 0; x < width; x++ {
				dst[x] = t1.data[base+x<<2+r]
			}
		}
	}
	return result
}

// decodeSigPropPass decodes the Significance Propagation Pass.
//
// The pass only codes samples that are not yet significant and have a
// significant neighbour, so the column word selects those rows as a bit mask and
// the loop visits only the set bits.
func (t1 *Decoder) decodeSigPropPass(raw bool) {
	width, height := t1.width, t1.height
	stripes := t1.stripeCount()
	flagStride := width + 2
	flags := t1.flags
	mqc := t1.mqc
	zeroTable := &stripeZeroContexts[t1.orientation]

	for s := 0; s < stripes; s++ {
		rows := height - s<<2
		if rows > 4 {
			rows = 4
		}
		valid := colSig & (uint32(1)<<uint(rows*3+2) - 1)
		fbase := (s+1)*flagStride + 1
		sflags := flags[fbase : fbase+width]
		for x := 0; x < width; x++ {
			f := uint32(sflags[x])
			eligible := valid &^ f
			if f == 0 || eligible == 0 {
				continue
			}
			// The sample itself, its two column neighbours, and the rows above
			// and below them cover every neighbour a candidate needs.
			adjacent := (f << 1) | (f >> 1)
			triplet := f | adjacent
			candidates := eligible & (adjacent | (triplet << 3) | (triplet >> 3))
			visited := uint32(0)
			for candidates != 0 {
				center := candidates & -candidates
				// The candidate mask only holds rows 0..3, so the shift is one
				// of 0, 3, 6, 9; masking it lets the compiler skip the
				// shift-count guard.
				shift := (uint(bits.TrailingZeros32(center)) - 4) & 15
				candidates ^= center
				contextID := int(zeroTable[uint32(sflags[x])>>shift&511])
				var bit int
				if raw {
					bit = mqc.RawDecode()
				} else {
					// TryDecode keeps the decision that needs no
					// renormalisation in this frame; only the rest pays a call.
					bit = mqc.TryDecode(contextID)
					if bit < 0 {
						bit = mqc.Decode(contextID)
					}
				}
				// A sample coded here counts as visited for the cleanup pass
				// whether or not it became significant. The bits stay in a
				// register until the column ends; they sit outside the nine-bit
				// neighbourhood window, so no context lookup reads them early.
				visited |= center
				if bit != 0 {
					t1.setSignificant(fbase+x, x, s, int(shift/3), raw)
					// The row below becomes a candidate once this one counts as
					// its significant neighbour.
					candidates |= eligible & (center << 3)
				}
			}
			sflags[x] |= uint64(visited) << 14
		}
	}
}

// decodeMagRefPass decodes the Magnitude Refinement Pass.
func (t1 *Decoder) decodeMagRefPass(raw bool) {
	width, height := t1.width, t1.height
	stripes := t1.stripeCount()
	flagStride := width + 2
	flags := t1.flags
	data := t1.data
	mqc := t1.mqc
	bitplane := t1.bitplane
	// The two reconstruction rules are selected once per pass instead of once
	// per refined sample, and the shift amounts fall out of the pass bit-plane.
	reconstruct := t1.reconstruction
	one := int32(1) << (uint(bitplane) & 31)
	poshalf := one >> 1

	for s := 0; s < stripes; s++ {
		rows := height - s<<2
		if rows > 4 {
			rows = 4
		}
		valid := colSig & (uint32(1)<<uint(rows*3+2) - 1)
		fbase := (s+1)*flagStride + 1
		// One slice per stripe bounds the column accesses, so the x loop needs no
		// check for them; the coefficient window below does the same for samples.
		sflags := flags[fbase : fbase+width]
		dbase := decColumnBase(width, s, 0)
		sdata := data[dbase : dbase+width<<2]
		for x := 0; x < width; x++ {
			f := uint32(sflags[x])
			// A sample is refined when it is significant and no pass has handled
			// it in this bit-plane yet.
			candidates := valid & f & colSig &^ (f >> 14)
			if candidates == 0 {
				continue
			}
			// Four samples of one column, with a constant slice length so the
			// per-candidate load and store carry no bounds check.
			d := x << 2
			col := sdata[d : d+4 : d+4]
			refined := uint32(0)
			for candidates != 0 {
				center := candidates & -candidates
				shift := (uint(bits.TrailingZeros32(center)) - 4) & 15
				candidates ^= center
				row := int(shift/3) & 3
				ctx := ctxMagBase
				if f&(center<<15) != 0 {
					ctx = ctxMagBase + 2
				} else if f>>shift&colNeighborMask != 0 {
					ctx = ctxMagBase + 1
				}
				var bit int
				if raw {
					bit = mqc.RawDecode()
				} else {
					bit = mqc.TryDecode(ctx)
					if bit < 0 {
						bit = mqc.Decode(ctx)
					}
				}
				current := col[row]
				if reconstruct {
					if (bit != 0) != (current < 0) {
						current += poshalf
					} else {
						current -= poshalf
					}
				} else if bit != 0 {
					if current >= 0 {
						current += one
					} else {
						current -= one
					}
				}
				col[row] = current
				refined |= center
			}
			sflags[x] |= uint64(refined)<<14 | uint64(refined)<<15
		}
	}
}

// decodeCleanupPass decodes the Cleanup Pass.
func (t1 *Decoder) decodeCleanupPass() {
	width, height := t1.width, t1.height
	stripes := t1.stripeCount()
	flagStride := width + 2
	flags := t1.flags
	mqc := t1.mqc
	zeroTable := &stripeZeroContexts[t1.orientation]

	for s := 0; s < stripes; s++ {
		rows := height - s<<2
		if rows > 4 {
			rows = 4
		}
		full := rows == 4
		valid := colSig & (uint32(1)<<uint(rows*3+2) - 1)
		fbase := (s+1)*flagStride + 1
		sflags := flags[fbase : fbase+width]
		for x := 0; x < width; x++ {
			f := uint32(sflags[x])
			// Every row still unseen in this bit-plane and not yet significant
			// stays a candidate.
			candidates := ^(f | (f >> 14)) & valid
			if full && f == 0 {
				// The whole column is empty, so run-length coding may apply.
				bit := mqc.TryDecode(CTXRL)
				if bit < 0 {
					bit = mqc.Decode(CTXRL)
				}
				if bit == 0 {
					continue
				}
				row := mqc.Decode(CTXUNI)<<1 | mqc.Decode(CTXUNI)
				t1.setSignificant(fbase+x, x, s, row, false)
				candidates &= valid << uint((row+1)*3)
			}
			for candidates != 0 {
				shift := (uint(bits.TrailingZeros32(candidates)) - 4) & 15
				candidates &= candidates - 1
				contextID := int(zeroTable[uint32(sflags[x])>>shift&511])
				bit := mqc.TryDecode(contextID)
				if bit < 0 {
					bit = mqc.Decode(contextID)
				}
				if bit != 0 {
					t1.setSignificant(fbase+x, x, s, int(shift/3), false)
				}
			}
			// The cleanup pass leaves no visited bit behind; an untouched column
			// has none to clear.
			if f&colVis != 0 {
				sflags[x] &^= uint64(colVis)
			}
		}
	}
}
func reconstructSignificantValue(bitplane int, sign int) int32 {
	one := int32(1) << (uint(bitplane) & 31)
	half := one >> 1
	val := one | half
	if sign != 0 {
		return -val
	}
	return val
}

func refineReconstructedValue(current int32, bitplane int, bit int) int32 {
	poshalf := (int32(1) << (uint(bitplane) & 31)) >> 1
	if (bit != 0) != (current < 0) {
		return current + poshalf
	}
	return current - poshalf
}
