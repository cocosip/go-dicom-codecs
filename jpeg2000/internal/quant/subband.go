package quant

import (
	"math"

	"github.com/cocosip/go-dicom-codecs/jpeg2000/internal/j2ksimd"
	"github.com/cocosip/go-dicom-codecs/jpeg2000/internal/planepool"
)

// nmseDecFracBits is the fractional precision of the classic tier-1 fixed-point
// coefficients (classic/t1's NMSEDecFracBits), so the classic quantizer scales
// the quantized coefficient back into that domain.
const nmseDecFracBits = 6

// Subband is the rectangle one subband occupies inside a coefficient plane.
// Index is the reference subband number (LL, HL1, LH1, HH1, ...); Band is the
// orientation (0=LL, 1=HL, 2=LH, 3=HH).
type Subband struct {
	Index            int
	Band             int
	OffsetX, OffsetY int
	Width, Height    int
}

// QuantizeFloatSubbands quantizes a float coefficient plane one subband at a
// time using the classic engine's runtime step sizes: the output is
// round-to-even((coeff/step) * 2^nmseDecFracBits). Samples of a subband that has
// no step size stay zero, matching the freshly allocated plane this replaces.
func QuantizeFloatSubbands(coeffs []float32, stride int, subbands []Subband, stepSizes []float64) []int32 {
	out := planepool.AcquireDirty(len(coeffs))
	if len(stepSizes) == 0 {
		// No quantization: round every sample.
		for i, v := range coeffs {
			out[i] = int32(math.RoundToEven(float64(v)))
		}
		return out
	}
	scale := float32(1 << nmseDecFracBits)
	for _, sb := range subbands {
		if sb.Width <= 0 || sb.Height <= 0 {
			continue
		}
		hasStep := sb.Index >= 0 && sb.Index < len(stepSizes)
		step := 0.0
		if hasStep {
			step = stepSizes[sb.Index]
		}
		for y := 0; y < sb.Height; y++ {
			row := (sb.OffsetY+y)*stride + sb.OffsetX
			if row >= len(coeffs) {
				break
			}
			width := sb.Width
			if row+width > len(coeffs) {
				width = len(coeffs) - row
			}
			dst := out[row : row+width]
			src := coeffs[row : row+width]
			if !hasStep {
				clear(dst)
				continue
			}
			if step <= 0 {
				for x := range dst {
					dst[x] = int32(math.RoundToEven(float64(src[x])))
				}
				continue
			}
		for x := range dst {
			// The reference divides in double precision, scales, converts to
			// float32, and only then rounds to nearest even (SSE cvt). Dividing
			// in float32 instead can cross a .5 boundary by one ULP.
			scaled := float32(float64(src[x]) / step * float64(scale))
			dst[x] = int32(math.RoundToEven(float64(scaled)))
		}
		}
	}
	return out
}

var irreversible97LowGain = []float64{1, 1.4021, 2.0304, 2.9012, 4.1153, 5.8245, 8.2388}
var irreversible97HighGain = []float64{1.4425, 1.9669, 2.8839, 4.1475, 5.8946, 8.3472}
var reversible53LowBIBO = []float64{1, 1.5, 1.625, 1.6875, 1.6963, 1.7067, 1.7116}
var reversible53HighBIBO = []float64{2, 2.5, 2.75, 2.8047, 2.8198, 2.8410}

type irreversibleState struct {
	kmax     int
	delta    float32
	deltaInv float32
}

func irreversibleSubbandState(encoded uint16, guardBits, band int) irreversibleState {
	bandScale := [...]float32{1, 2, 2, 4}
	epsilon := int(encoded >> 11)
	kmax := epsilon - 1 + guardBits
	mantissa := float32(int(encoded&0x7ff)|0x800) * bandScale[band]
	mantissa /= float32(1 << 11)
	mantissa /= float32(uint32(1) << epsilon)
	delta := mantissa / float32(uint32(1)<<(31-kmax))
	return irreversibleState{
		kmax:     kmax,
		delta:    delta,
		deltaInv: float32(1) / delta,
	}
}

func quantizeIrreversible(coefficients []float32, deltaInv float32) []int32 {
	quantized := make([]int32, len(coefficients))
	for i, coefficient := range coefficients {
		quantized[i] = quantizeNativeSIMD(coefficient, deltaInv)
	}
	return quantized
}

func quantizeNativeSIMD(coefficient, deltaInv float32) int32 {
	product := coefficient * deltaInv
	return int32(math.RoundToEven(float64(product)))
}

// ApplyIrreversibleQuantization quantizes a float coefficient plane with the
// HT engine per-subband QCD state: the output is round-to-even(coeff/delta).
// Bands without a quantization step keep zero coefficients.
func ApplyIrreversibleQuantization(coeffs []float32, stride int, subbands []Subband, encodedSteps []uint16, guardBits int) []int32 {
	quantized := planepool.AcquireDirty(len(coeffs))
	for _, sb := range subbands {
		if sb.Width <= 0 || sb.Height <= 0 {
			continue
		}
		var state irreversibleState
		hasStep := sb.Index >= 0 && sb.Index < len(encodedSteps)
		if hasStep {
			state = irreversibleSubbandState(encodedSteps[sb.Index], guardBits, sb.Band)
		}
		for y := 0; y < sb.Height; y++ {
			row := (sb.OffsetY+y)*stride + sb.OffsetX
			if row >= len(coeffs) {
				break
			}
			width := sb.Width
			if row+width > len(coeffs) {
				width = len(coeffs) - row
			}
			dst := quantized[row : row+width]
			src := coeffs[row : row+width]
			if !hasStep {
				// The allocation this buffer replaces started zeroed, and a band
				// without a quantization step leaves its coefficients at zero.
				clear(dst)
				continue
			}
			// The kernel rounds the scaled samples the way the scalar helper
			// does, so it takes the whole row when the vector unit is present
			// and the loop below finishes the tail.
			done := 0
			if j2ksimd.HasAVX2() {
				done = j2ksimd.RoundFloat32ToInt32(dst, src, state.deltaInv)
			}
			for ; done < len(dst); done++ {
				dst[done] = quantizeNativeSIMD(src[done], state.deltaInv)
			}
		}
	}
	return quantized
}

func irreversibleCodeblockWords(coefficients []float32, deltaInv float32) []uint32 {
	quantized := quantizeIrreversible(coefficients, deltaInv)
	words := make([]uint32, len(quantized))
	for i, value := range quantized {
		if value < 0 {
			words[i] = 0x80000000 | uint32(-value)
		} else {
			words[i] = uint32(value)
		}
	}
	return words
}
