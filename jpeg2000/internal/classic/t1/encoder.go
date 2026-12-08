package t1

import (
	"fmt"
	"math"
	"math/bits"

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
	roishift         int  // ROI shift value
	cblkstyle        int  // Code-block style flags
	resetctx         bool // Reset context on each pass
	termall          bool // Terminate all passes
	segmentation     bool // Use segmentation symbols
	nmseDecFracBits  int  // Number of T1_NMSEDEC_FRACBITS already present in data
	// nmseEnabled records whether the caller reads the per-pass NMSE sums. A
	// single-layer encode discards them, so the passes skip the lookup tables.
	nmseEnabled      bool
	distortionWeight float64
	distortionModel  struct {
		enabled  bool
		mctNorm  float64
		dwtNorm  float64
		stepSize float64
		log2Gain int
	}
}

// magnitude returns the magnitude of a coefficient without branching on its
// sign, which a codeword's sign makes unpredictable.
func magnitude(value int32) int32 {
	mask := value >> 31
	return (value ^ mask) - mask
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
	t1.distortionModel.enabled = false
	t1.distortionModel.mctNorm = 0
	t1.distortionModel.dwtNorm = 0
	t1.distortionModel.stepSize = 0
	t1.distortionModel.log2Gain = 0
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

// SetNMSEDecFractionalBits records how many reference fractional NMSE bits are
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

// SetDistortionWeight applies the reference's weighted MSE scale to per-pass
// nmsedec values before they are used by PCRD layer allocation.
func (t1 *Encoder) SetDistortionWeight(weight float64) {
	if weight <= 0 {
		weight = 1
	}
	t1.distortionWeight = weight
}

// SetDistortionParameters configures t1_getwmsedec-compatible
// per-pass weighted MSE calculation for irreversible transforms.
func (t1 *Encoder) SetDistortionParameters(mctNorm, dwtNorm, stepSize float64, log2Gain int) {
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
	t1.distortionModel.enabled = true
	t1.distortionModel.mctNorm = mctNorm
	t1.distortionModel.dwtNorm = dwtNorm
	t1.distortionModel.stepSize = stepSize
	t1.distortionModel.log2Gain = log2Gain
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
	t1.nmseEnabled = false

	t1.loadCoefficients(data)

	// Determine maximum bit-plane
	maxBitplane := t1.findMaxBitplane()

	if maxBitplane < 0 {
		// Preserve the single-layer encoder's established empty-block stream.
		t1.mqe = mqc.NewMQEncoder(NUMCONTEXTS)
		return t1.mqe.Flush(), nil
	}
	if maxBitplane < t1.nmseDecFracBits {
		// reference stores T1 coefficients with NMSEDEC fractional bits. A block
		// with no magnitude bit above that scale has numbps == 0 and no passes.
		return []byte{}, nil
	}

	// Initialize MQ encoder with reference default context states
	t1.mqe = mqc.NewMQEncoder(NUMCONTEXTS)
	t1.mqe.SetContextState(CTXUNI, 46)
	t1.mqe.SetContextState(CTXRL, 3)
	t1.mqe.SetContextState(CTXZCSTART, 4)

	// Encode passes using reference sequencing:
	// - First pass is Cleanup on the highest bit-plane.
	// - Subsequent bit-planes use SPP, MRP, CP.
	passIdx := 0
	passType := 2
	prevTerminated := false
	for t1.bitplane = maxBitplane; t1.bitplane >= t1.nmseDecFracBits && passIdx < numPasses; {
		startBitplane := passType == 0 || (passType == 2 && passIdx == 0)
		if startBitplane {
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

	// Find maximum absolute value. The magnitude is branch-free so the scan does
	// not stall on an unpredictable sign.
	for _, val := range t1.data {
		if abs := magnitude(val); abs > maxAbs {
			maxAbs = abs
		}
	}

	if maxAbs == 0 {
		return -1 // All zeros
	}

	// Find the highest bit set
	return bits.Len32(uint32(maxAbs)) - 1
}

// encodeSigPropPass encodes the Significance Propagation Pass.
//
// The pass codes the coefficients that are not yet significant and have a
// significant neighbour, so the column word selects those rows as one bit mask
// and the loop visits only the set bits.
func (t1 *Encoder) encodeSigPropPass(raw bool) int {
	flagStride := t1.width + 2
	rowSamples := t1.dataStride()
	width, height := t1.width, t1.height
	stripes := t1.stripeCount()
	bitplane := uint(t1.bitplane) & 31
	flags := t1.flags
	data := t1.data
	mqe := t1.mqe
	zeroTable := &stripeZeroContexts[t1.orientation]
	nmsedec := 0
	nmseShift, nmseBitplane := t1.nmseScale()
	// The significance lookup table, its fractional shift and its bit-plane are
	// fixed for the whole pass, so a coefficient costs one shift and one read.
	sigTable := nmseSigTable(nmseBitplane)
	nmse := t1.nmseEnabled
	nmseShift &= 31
	nmseBp := uint(nmseBitplane) & 31

	for s := 0; s < stripes; s++ {
		rows := height - s<<2
		if rows > 4 {
			rows = 4
		}
		valid := colSig & (uint32(1)<<uint(rows*3+2) - 1)
		fbase := (s+1)*flagStride + 1
		dbase := s * rowSamples
		// One slice per stripe bounds the column accesses, so the x loop needs no
		// check for them; the coefficient window below does the same for samples.
		sflags := flags[fbase : fbase+width]
		sdata := data[dbase : dbase+width<<2]
		for x := 0; x < width; x++ {
			fi := fbase + x
			f := uint32(sflags[x])
			eligible := valid &^ f
			if f == 0 || eligible == 0 {
				continue
			}
			// The sample itself, its two column neighbours, and the rows above
			// and below them cover every neighbour a candidate can have.
			adjacent := (f << 1) | (f >> 1)
			triplet := f | adjacent
			candidates := eligible & (adjacent | (triplet << 3) | (triplet >> 3))
			if candidates == 0 {
				continue
			}
			d := x << 2
			// Four samples of one column, with a constant slice length so the
			// per-candidate load carries no bounds check.
			col := sdata[d : d+4 : d+4]
			visited := uint32(0)
			for candidates != 0 {
				center := candidates & -candidates
				shift := (uint(bits.TrailingZeros32(center)) - 4) & 15
				row := int(shift/3) & 3
				candidates ^= center

				value := col[row]
				absVal := magnitude(value)
				isSig := int((absVal >> bitplane) & 1)
				ctx := zeroTable[uint32(sflags[x])>>shift&511]
				if raw {
					mqe.BypassEncode(isSig)
				} else {
					if !mqe.TryEncode(isSig, int(ctx)) {
						mqe.Encode(isSig, int(ctx))
					}
				}

				// A coefficient coded here counts as visited for the following
				// passes whether or not it became significant. The bits stay in
				// a register until the column ends; they sit outside the nine-bit
				// neighbourhood window, so no context lookup reads them early.
				visited |= center
				if isSig == 0 {
					continue
				}
				if nmse {
					nmsedec += sigTable[(uint32(absVal)<<nmseShift>>nmseBp)&((1<<t1NMSEDecBits)-1)]
				}
				t1.encodeSignificant(fi, row, shift, value, raw)
				// The row below becomes a candidate once this one counts as its
				// significant neighbour.
				candidates |= eligible & (center << 3)
			}
			sflags[x] |= uint64(visited) << 14
		}
	}

	return nmsedec
}

// encodeMagRefPass encodes the Magnitude Refinement Pass.
func (t1 *Encoder) encodeMagRefPass(raw bool) int {
	flagStride := t1.width + 2
	rowSamples := t1.dataStride()
	width, height := t1.width, t1.height
	stripes := t1.stripeCount()
	bitplane := uint(t1.bitplane) & 31
	flags := t1.flags
	data := t1.data
	mqe := t1.mqe
	nmsedec := 0
	nmseShift, nmseBitplane := t1.nmseScale()
	refTable := nmseRefTable(nmseBitplane)
	nmse := t1.nmseEnabled
	nmseShift &= 31
	nmseBp := uint(nmseBitplane) & 31

	for s := 0; s < stripes; s++ {
		rows := height - s<<2
		if rows > 4 {
			rows = 4
		}
		valid := colSig & (uint32(1)<<uint(rows*3+2) - 1)
		fbase := (s+1)*flagStride + 1
		dbase := s * rowSamples
		sflags := flags[fbase : fbase+width]
		sdata := data[dbase : dbase+width<<2]
		for x := 0; x < width; x++ {
			f := uint32(sflags[x])
			// A coefficient is refined when it is significant and no earlier
			// pass of this bit-plane handled it.
			candidates := valid & f & colSig &^ (f >> 14)
			if candidates == 0 {
				continue
			}
			d := x << 2
			col := sdata[d : d+4 : d+4]
			refined := uint32(0)
			for candidates != 0 {
				center := candidates & -candidates
				shift := (uint(bits.TrailingZeros32(center)) - 4) & 15
				row := int(shift/3) & 3
				candidates ^= center

				absVal := magnitude(col[row])
				refBit := int((absVal >> bitplane) & 1)
				ctx := ctxMagBase
				if f&(center<<15) != 0 {
					ctx = ctxMagBase + 2
				} else if f>>shift&colNeighborMask != 0 {
					ctx = ctxMagBase + 1
				}
				if nmse {
					nmsedec += refTable[(uint32(absVal)<<nmseShift>>nmseBp)&((1<<t1NMSEDecBits)-1)]
				}
				if raw {
					mqe.BypassEncode(refBit)
				} else {
					if !mqe.TryEncode(refBit, ctx) {
						mqe.Encode(refBit, ctx)
					}
				}

				// A refined coefficient keeps its magnitude state for every
				// later bit-plane. The bits stay in a register until the column
				// ends, because they sit outside the neighbourhood window.
				refined |= center
			}
			sflags[x] |= uint64(refined) << 15
		}
	}

	return nmsedec
}

// encodeCleanupPass encodes the Cleanup Pass.
func (t1 *Encoder) encodeCleanupPass() int {
	flagStride := t1.width + 2
	rowSamples := t1.dataStride()
	width, height := t1.width, t1.height
	stripes := t1.stripeCount()
	bitplane := uint(t1.bitplane) & 31
	flags := t1.flags
	data := t1.data
	mqe := t1.mqe
	zeroTable := &stripeZeroContexts[t1.orientation]
	nmsedec := 0
	nmseShift, nmseBitplane := t1.nmseScale()
	sigTable := nmseSigTable(nmseBitplane)
	nmse := t1.nmseEnabled
	nmseShift &= 31
	nmseBp := uint(nmseBitplane) & 31

	for s := 0; s < stripes; s++ {
		rows := height - s<<2
		if rows > 4 {
			rows = 4
		}
		full := rows == 4
		valid := colSig & (uint32(1)<<uint(rows*3+2) - 1)
		fbase := (s+1)*flagStride + 1
		dbase := s * rowSamples
		sflags := flags[fbase : fbase+width]
		sdata := data[dbase : dbase+width<<2]
		for x := 0; x < width; x++ {
			fi := fbase + x
			f := uint32(sflags[x])
			// Every row still unseen in this bit-plane and not yet significant
			// stays a candidate.
			candidates := ^(f | (f >> 14)) & valid
			if candidates == 0 {
				sflags[x] &^= uint64(colVis)
				continue
			}
			d := x << 2
			col := sdata[d : d+4 : d+4]
			if full && f == 0 {
				// The whole column is empty, so run-length coding may apply.
				// Every row is tested unconditionally: the scan has no branch to
				// mispredict, and one mask names the first significant row.
				mag := [4]int32{
					magnitude(col[0]), magnitude(col[1]),
					magnitude(col[2]), magnitude(col[3]),
				}
				sigMask := uint32(mag[0]>>bitplane&1) |
					uint32(mag[1]>>bitplane&1)<<1 |
					uint32(mag[2]>>bitplane&1)<<2 |
					uint32(mag[3]>>bitplane&1)<<3
				firstSig := -1
				if sigMask != 0 {
					firstSig = bits.TrailingZeros32(sigMask)
				}
				runLength := 0
				if firstSig >= 0 {
					runLength = 1
				}
				if !mqe.TryEncode(runLength, CTXRL) {
					mqe.Encode(runLength, CTXRL)
				}
				if runLength == 0 {
					continue
				}
				mqe.Encode((firstSig>>1)&1, CTXUNI)
				mqe.Encode(firstSig&1, CTXUNI)

				// The first coefficient of the run is significant by
				// construction and carries no significance bit.
				value := col[firstSig&3]
				absVal := mag[firstSig&3]
				if nmse {
					nmsedec += sigTable[(uint32(absVal)<<nmseShift>>nmseBp)&((1<<t1NMSEDecBits)-1)]
				}
				t1.encodeSignificant(fi, firstSig, uint(3*firstSig), value, false)
				candidates &= valid << uint((firstSig+1)*3)
			}
			for candidates != 0 {
				shift := (uint(bits.TrailingZeros32(candidates)) - 4) & 15
				row := int(shift/3) & 3
				candidates &= candidates - 1

				value := col[row]
				absVal := magnitude(value)
				isSig := int((absVal >> bitplane) & 1)
				ctx := zeroTable[uint32(sflags[x])>>shift&511]
				if !mqe.TryEncode(isSig, int(ctx)) {
					mqe.Encode(isSig, int(ctx))
				}
				if isSig == 0 {
					continue
				}
				if nmse {
					nmsedec += sigTable[(uint32(absVal)<<nmseShift>>nmseBp)&((1<<t1NMSEDecBits)-1)]
				}
				t1.encodeSignificant(fi, row, shift, value, false)
			}
			// The cleanup pass leaves no visited bit behind.
			sflags[x] &^= uint64(colVis)
		}
	}

	return nmsedec
}

// encodeSignificant codes the sign of a coefficient that just became
// significant and marks its neighbourhood.
func (t1 *Encoder) encodeSignificant(fi, row int, shift uint, value int32, raw bool) {
	// Callers derive shift from a bit in the candidate mask, where it is one of
	// 0, 3, 6, or 9; the mask lets the compiler prove the shift-count range.
	shift &= 15
	flags := t1.flags
	mask := uint64(1)
	signBit := 0
	if value < 0 {
		signBit = 1
		mask |= 1 << 32
	}
	if raw {
		t1.mqe.BypassEncode(signBit)
	} else {
		word := flags[fi]
		significance := stripeCardinal(uint32(word) >> shift)
		signs := stripeCardinal(uint32(word >> (32 + shift)))
		entry := stripeSignContexts[significance|signs<<4]
		if entry.pred {
			signBit ^= 1
		}
		if !t1.mqe.TryEncode(signBit, int(entry.ctx)) {
			t1.mqe.Encode(signBit, int(entry.ctx))
		}
	}
	markStripeSignificant(flags, t1.width+2, fi, row, mask)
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
