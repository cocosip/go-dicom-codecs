package wavelet

import (
	"math"

	"github.com/cocosip/go-dicom-codecs/jpeg2000/internal/dwt97quad"
	"github.com/cocosip/go-dicom-codecs/jpeg2000/internal/f32"
	"github.com/cocosip/go-dicom-codecs/jpeg2000/internal/j2ksimd"
	"github.com/cocosip/go-dicom-codecs/jpeg2000/internal/planepool"
	"github.com/cocosip/go-dicom-codecs/jpeg2000/internal/waveletcol"
)

// DWT97 implements the 9/7 irreversible wavelet transform
// Used for lossy JPEG 2000 compression
// Reference: ISO/IEC 15444-1:2019 Annex F

// 9/7 filter coefficients (Cohen-Daubechies-Feauveau)
const (
	// From reference table F.4 from the standard
	alpha97 = -1.586134342 // dwt_alpha
	beta97  = -0.052980118 // dwt_beta
	gamma97 = 0.882911075  // dwt_gamma
	delta97 = 0.443506852  // dwt_delta

	// Normalization factors
	K97    = 1.230174105 // K
	invK97 = 0.812893066 // invK = 1.0 / 1.230174105
	// twoInvK97 is the reference's historic high-pass decode scale
	// (BUG_WEIRD_TWO_INVK). HT engine uses the exact 1/K instead.
	twoInvK97 = 1.625732422
)

// Profile carries the values that differ between the two engines. The lifting
// steps themselves are shared; only the synthesis high-pass scale and the
// one-sample parity rule are engine-specific.
type Profile struct {
	// HighScale multiplies the high-pass band during synthesis.
	HighScale float32
	// ScaleSingleSample enables the HT engine's one-sample parity scaling:
	// an odd-origin single sample doubles on analysis and halves on synthesis.
	ScaleSingleSample bool
}

var (
	// Reference97 matches the classic engine's dwt_decode_1_97 scaling.
	Reference97 = Profile{HighScale: float32(twoInvK97)}
	// HT97 matches the HT engine's exact 1/K synthesis scale.
	HT97 = Profile{
		HighScale:         float32(1) / float32(K97),
		ScaleSingleSample: true,
	}
)

// dwt97RowMin is the shortest cas0 line the within-row AVX2 kernel is asked to
// lift. Below it no vector group fills, so the scalar line transform is
// cheaper.
const dwt97RowMin = 16

// Forward97_1D performs the forward 9/7 wavelet transform on a 1D signal
// Separates the signal into low-pass (L) and high-pass (H) subbands
// Input: data (will be modified in-place)
// Output: first half = L (approximation), second half = H (detail)
//
// Note: Uses floating-point arithmetic (irreversible/lossy)
func Forward97_1D(data []float64, p Profile) {
	Forward97_1DWithParity(data, true, p)
}

// Forward97_1DWithParity performs the forward 9/7 wavelet transform on a 1D signal.
// even=true means low-pass starts at even indices (cas=0). even=false means odd (cas=1).
func Forward97_1DWithParity(data []float64, even bool, p Profile) {
	floatData := ConvertFloat64ToFloat32(data)
	Forward97_1DFloat32WithParity(floatData, even, p)
	for i, v := range floatData {
		data[i] = float64(v)
	}
}

// Forward97_1DFloat32WithParity performs the forward 9/7 transform on float32 data.
func Forward97_1DFloat32WithParity(data []float32, even bool, p Profile) {
	forward97_1DFloat32(data, nil, even, p)
}

// forward97_1DFloat32 takes the deinterleave scratch from the caller, so a 2D
// pass reuses one buffer per line instead of allocating one per transform.
func forward97_1DFloat32(data, scratch []float32, even bool, p Profile) {
	width := len(data)
	if width == 1 {
		if p.ScaleSingleSample && !even {
			data[0] *= 2
		}
		return
	}
	if width == 0 {
		return
	}
	if even && width >= dwt97RowMin && len(scratch) >= width && j2ksimd.HasAVX2() {
		j2ksimd.Forward97Cas0Row(data, scratch[:width])
		return
	}

	// Calculate sn (low-pass count) and dn (high-pass count)
	var sn, dn int32
	if even {
		sn = int32((width + 1) >> 1)
		dn = int32(width) - sn
	} else {
		sn = int32(width >> 1)
		dn = int32(width) - sn
	}

	// Work directly on interleaved data, matching the scalar C references.
	var a, b int32
	if even {
		a = 0 // Low-pass at even indices
		b = 1 // High-pass at odd indices
	} else {
		a = 1 // Low-pass at odd indices
		b = 0 // High-pass at even indices
	}

	// Apply lifting steps directly on interleaved data
	// Step 1: alpha (predict 1)
	encodeStep2_97Float32(data, a, b+1, dn, min32(dn, sn-b), alpha97)

	// Step 2: beta (update 1)
	encodeStep2_97Float32(data, b, a+1, sn, min32(sn, dn-a), beta97)

	// Step 3: gamma (predict 2)
	encodeStep2_97Float32(data, a, b+1, dn, min32(dn, sn-b), gamma97)

	// Step 4: delta (update 2)
	encodeStep2_97Float32(data, b, a+1, sn, min32(sn, dn-a), delta97)

	// Normalization (scale)
	if a == 0 {
		encodeStep1Combined97Float32(data, sn, dn, invK97, K97)
	} else {
		encodeStep1Combined97Float32(data, dn, sn, K97, invK97)
	}

	// Deinterleave to [L | H] format
	deinterleaveH97Float32(data, dn, sn, even, scratch)
}

func encodeStep2_97Float32(data []float32, flStart, fwStart int32, end, m int32, c float64) {
	imax := min32(end, m)
	c32 := float32(c)

	if imax > 0 {
		fw := fwStart
		fl := flStart
		data[fw-1] = f32.Add(data[fw-1], f32.Mul(f32.Add(data[fl], data[fw]), c32))
		fw += 2

		for i := int32(1); i < imax; i++ {
			data[fw-1] = f32.Add(data[fw-1], f32.Mul(f32.Add(data[fw-2], data[fw]), c32))
			fw += 2
		}
	}

	if m < end {
		fw := fwStart + 2*m
		data[fw-1] = f32.Add(data[fw-1], f32.Mul(f32.Mul(2, data[fw-2]), c32))
	}
}

func encodeStep1Combined97Float32(data []float32, itersC1, itersC2 int32, c1, c2 float64) {
	itersCommon := min32(itersC1, itersC2)
	c1f := float32(c1)
	c2f := float32(c2)

	var i int32
	fw := int32(0)
	for i = 0; i < itersCommon; i++ {
		data[fw] = f32.Mul(data[fw], c1f)
		data[fw+1] = f32.Mul(data[fw+1], c2f)
		fw += 2
	}

	if i < itersC1 {
		data[fw] = f32.Mul(data[fw], c1f)
	} else if i < itersC2 {
		data[fw+1] = f32.Mul(data[fw+1], c2f)
	}
}

func deinterleaveH97Float32(data []float32, dn, sn int32, even bool, scratch []float32) {
	width := int(dn + sn)
	var tmp []float32
	if cap(scratch) >= width {
		tmp = scratch[:width]
	} else {
		tmp = make([]float32, width)
	}

	if even {
		for i := int32(0); i < sn; i++ {
			tmp[i] = data[2*i]
		}
		for i := int32(0); i < dn; i++ {
			tmp[sn+i] = data[2*i+1]
		}
	} else {
		for i := int32(0); i < sn; i++ {
			tmp[i] = data[2*i+1]
		}
		for i := int32(0); i < dn; i++ {
			tmp[sn+i] = data[2*i]
		}
	}

	copy(data, tmp)
}

func min32(a, b int32) int32 {
	if a < b {
		return a
	}
	return b
}

// Inverse97_1D performs the inverse 9/7 wavelet transform on a 1D signal
// Reconstructs the original signal from L and H subbands
// Input: data with first half = L, second half = H (will be modified in-place)
// Output: reconstructed signal
func Inverse97_1D(data []float64, p Profile) {
	Inverse97_1DWithParity(data, true, p)
}

// Inverse97_1DWithParity performs the inverse 9/7 wavelet transform on a 1D signal.
// even=true means low-pass starts at even indices (cas=0). even=false means odd (cas=1).
func Inverse97_1DWithParity(data []float64, even bool, p Profile) {
	floatData := ConvertFloat64ToFloat32(data)
	Inverse97_1DFloat32WithParity(floatData, even, p)
	for i, v := range floatData {
		data[i] = float64(v)
	}
}

// Inverse97_1DFloat32WithParity applies the inverse 9/7 transform to one line.
func Inverse97_1DFloat32WithParity(data []float32, even bool, p Profile) {
	tmp := make([]float32, len(data))
	inverse97_1D(data, tmp, even, p)
}

// inverse97_1D applies the inverse 9/7 transform in place on data, using tmp
// for the final interleave. Both halves stay in data, so no per-line copies
// are made for the lifting steps or the output. The profile supplies the
// engine's synthesis high-pass scale.
func inverse97_1D(data, tmp []float32, even bool, p Profile) {
	width := len(data)
	if width == 0 {
		return
	}
	if width == 1 {
		if p.ScaleSingleSample && !even {
			data[0] *= 0.5
		}
		return
	}
	if even && width >= dwt97RowMin && len(tmp) >= width && j2ksimd.HasAVX2() {
		j2ksimd.Inverse97Cas0Row(data, tmp[:width], float32(K97), p.HighScale)
		return
	}

	var lowCount int
	if even {
		lowCount = (width + 1) >> 1
	} else {
		lowCount = width >> 1
	}
	low := data[:lowCount]
	high := data[lowCount:]

	k := float32(K97)
	for i := range low {
		low[i] = f32.Mul(low[i], k)
	}
	for i := range high {
		high[i] = f32.Mul(high[i], p.HighScale)
	}

	steps := [...]float32{float32(delta97), float32(gamma97), float32(beta97), float32(alpha97)}
	augmented, other := low, high
	stepEven := even
	for _, coefficient := range steps {
		start := 1
		if stepEven {
			start = 0
		}
		for i := range augmented {
			left := symmetric97(other, start+i-1)
			right := symmetric97(other, start+i)
			augmented[i] = f32.Sub(augmented[i], f32.Mul(coefficient, f32.Add(left, right)))
		}
		augmented, other = other, augmented
		stepEven = !stepEven
	}

	lowIndex, highIndex := 0, 0
	position := 0
	if !even {
		tmp[position] = high[highIndex]
		position++
		highIndex++
	}
	for position+1 < width {
		tmp[position] = low[lowIndex]
		tmp[position+1] = high[highIndex]
		position += 2
		lowIndex++
		highIndex++
	}
	if position < width {
		tmp[position] = low[lowIndex]
	}
	copy(data, tmp[:width])
}

func symmetric97(values []float32, index int) float32 {
	if index < 0 {
		return values[0]
	}
	if index >= len(values) {
		return values[len(values)-1]
	}
	return values[index]
}

// Forward97_2D performs the forward 9/7 wavelet transform on a 2D image
func Forward97_2D(data []float64, width, height, stride int, p Profile) {
	Forward97_2DWithParity(data, width, height, stride, true, true, p)
}

// Forward97_2DWithParity performs the forward 9/7 wavelet transform on a 2D image
// IMPORTANT: Analysis runs VERTICAL (columns) first, then HORIZONTAL (rows).
func Forward97_2DWithParity(data []float64, width, height, stride int, evenRow, evenCol bool, p Profile) {
	floatData := ConvertFloat64ToFloat32(data)
	Forward97_2DFloat32WithParity(floatData, width, height, stride, evenRow, evenCol, p)
	for i, v := range floatData {
		data[i] = float64(v)
	}
}

// Forward97_2DFloat32WithParity performs the forward 9/7 transform on float32 data.
func Forward97_2DFloat32WithParity(data []float32, width, height, stride int, evenRow, evenCol bool, p Profile) {
	if width <= 1 && height <= 1 {
		return
	}

	// Transform columns (vertical pass).
	if height > 1 {
		// The cas0 branch runs eight columns per instruction group on a gathered
		// oct block when AVX2 is available, four columns on a quad block
		// otherwise. Every other shape keeps the scalar line loop.
		if evenCol && height > 2 && j2ksimd.HasAVX2() {
			waveletcol.ForColumnOctsDst(data, width, height, stride, func(block, spare []float32, octs, height int, dst []float32, dstStride, dstOcts int) {
				dwt97quad.Forward97OctsDst(block, spare, octs, height, dst, dstStride, dstOcts)
			})
		} else if evenCol && height > 2 {
			waveletcol.ForColumnQuads(data, width, height, stride, func(block, out []float32, quads, height int) {
				dwt97quad.Forward97Quads(block, out, quads, height)
			})
		} else {
			scratch := make([]float32, max(width, height))
			waveletcol.ForColumns(data, width, height, stride, func(line []float32) {
				forward97_1DFloat32(line, scratch, evenCol, p)
			})
		}
	}

	// Transform rows (horizontal pass); rows are contiguous, so they are
	// transformed in place instead of through a gather/scatter copy.
	if width > 1 {
		scratch := make([]float32, width)
		for y := 0; y < height; y++ {
			forward97_1DFloat32(data[y*stride:y*stride+width], scratch, evenRow, p)
		}
	}
}

// Inverse97_2D performs the inverse 9/7 wavelet transform on a 2D image
func Inverse97_2D(data []float64, width, height, stride int, p Profile) {
	Inverse97_2DWithParity(data, width, height, stride, true, true, p)
}

// Inverse97_2DWithParity performs the inverse 9/7 wavelet transform on a 2D image
// IMPORTANT: Inverse order - HORIZONTAL (rows) first, then VERTICAL (columns).
func Inverse97_2DWithParity(data []float64, width, height, stride int, evenRow, evenCol bool, p Profile) {
	floatData := ConvertFloat64ToFloat32(data)
	Inverse97_2DFloat32WithParity(floatData, width, height, stride, evenRow, evenCol, p)
	for i, v := range floatData {
		data[i] = float64(v)
	}
}

// ForwardMultilevel97 performs multilevel 9/7 wavelet decomposition
func ForwardMultilevel97(data []float64, width, height, levels int, p Profile) {
	ForwardMultilevel97WithParity(data, width, height, levels, 0, 0, p)
}

// ForwardMultilevel97WithParity performs multilevel 9/7 wavelet decomposition with origin parity
func ForwardMultilevel97WithParity(data []float64, width, height, levels int, x0, y0 int, p Profile) {
	floatData := ConvertFloat64ToFloat32(data)
	ForwardMultilevel97Float32WithParity(floatData, width, height, levels, x0, y0, p)
	for i, v := range floatData {
		data[i] = float64(v)
	}
}

// Inverse97_2DFloat32WithParity applies synthesis in horizontal then vertical
// order, allocating the line scratch once per pass.
func Inverse97_2DFloat32WithParity(data []float32, width, height, stride int, evenRow, evenCol bool, p Profile) {
	if width <= 1 && height <= 1 {
		return
	}

	scratch := width
	if height > scratch {
		scratch = height
	}
	tmp := make([]float32, scratch)

	if width > 1 {
		for y := 0; y < height; y++ {
			inverse97_1D(data[y*stride:y*stride+width], tmp[:width], evenRow, p)
		}
	}

	if height > 1 {
		// The cas0 branch runs eight columns per instruction group on a gathered
		// oct block when AVX2 is available, four columns on a quad block
		// otherwise. Every other shape keeps the scalar line loop.
		if evenCol && height > 2 && j2ksimd.HasAVX2() {
			waveletcol.ForColumnOcts(data, width, height, stride, func(block, out []float32, octs, height int) {
				dwt97quad.Inverse97Octs(block, out, octs, height, float32(K97), p.HighScale)
			})
		} else if evenCol && height > 2 {
			waveletcol.ForColumnQuads(data, width, height, stride, func(block, out []float32, quads, height int) {
				dwt97quad.Inverse97Quads(block, out, quads, height, float32(K97), p.HighScale)
			})
		} else {
			waveletcol.ForColumns(data, width, height, stride, func(line []float32) {
				inverse97_1D(line, tmp[:height], evenCol, p)
			})
		}
	}
}

// ForwardMultilevel97Float32WithParity performs multilevel 9/7 decomposition.
func ForwardMultilevel97Float32WithParity(data []float32, width, height, levels int, x0, y0 int, p Profile) {
	originalStride := width
	curWidth := width
	curHeight := height
	curX0 := x0
	curY0 := y0

	for level := 0; level < levels; level++ {
		if curWidth <= 1 && curHeight <= 1 {
			break
		}

		evenRow := isEven(curX0)
		evenCol := isEven(curY0)

		Forward97_2DFloat32WithParity(data, curWidth, curHeight, originalStride, evenRow, evenCol, p)

		curWidth, curHeight, curX0, curY0 = nextLowpassWindow(curWidth, curHeight, curX0, curY0)
	}
}

// InverseMultilevel97 performs multilevel 9/7 wavelet reconstruction
func InverseMultilevel97(data []float64, width, height, levels int, p Profile) {
	InverseMultilevel97WithParity(data, width, height, levels, 0, 0, p)
}

// InverseMultilevel97WithParity performs multilevel 9/7 wavelet reconstruction with origin parity
func InverseMultilevel97WithParity(data []float64, width, height, levels int, x0, y0 int, p Profile) {
	floatData := ConvertFloat64ToFloat32(data)
	InverseMultilevel97Float32WithParity(floatData, width, height, levels, x0, y0, p)
	for i, v := range floatData {
		data[i] = float64(v)
	}
}

// InverseMultilevel97Float32WithParity reconstructs irreversible decoder
// samples from dequantized float32 subbands.
func InverseMultilevel97Float32WithParity(data []float32, width, height, levels int, x0, y0 int, p Profile) {
	originalStride := width

	levelWidths := make([]int, levels+1)
	levelHeights := make([]int, levels+1)
	levelX0 := make([]int, levels+1)
	levelY0 := make([]int, levels+1)
	levelWidths[0] = width
	levelHeights[0] = height
	levelX0[0] = x0
	levelY0[0] = y0

	for i := 1; i <= levels; i++ {
		levelWidths[i], levelHeights[i], levelX0[i], levelY0[i] = nextLowpassWindow(
			levelWidths[i-1], levelHeights[i-1], levelX0[i-1], levelY0[i-1],
		)
	}

	for level := levels - 1; level >= 0; level-- {
		curWidth := levelWidths[level]
		curHeight := levelHeights[level]
		evenRow := isEven(levelX0[level])
		evenCol := isEven(levelY0[level])

		Inverse97_2DFloat32WithParity(data, curWidth, curHeight, originalStride, evenRow, evenCol, p)
	}
}

// ConvertInt32ToFloat64 converts a slice of int32 to float64 values.
func ConvertInt32ToFloat64(data []int32) []float64 {
	result := make([]float64, len(data))
	for i, v := range data {
		result[i] = float64(v)
	}
	return result
}

// ConvertInt32ToFloat32 converts a slice of int32 to the irreversible sample type.
func ConvertInt32ToFloat32(data []int32) []float32 {
	result := make([]float32, len(data))
	return ConvertInt32ToFloat32Into(result, data)
}

// ConvertInt32ToFloat32Into converts into a caller-supplied plane, taking one
// from the scratch pool when the caller's is too small. A decoder that runs one
// conversion per tile reuses the same memory instead of allocating — and having
// the allocator zero — a full plane every time.
func ConvertInt32ToFloat32Into(dst []float32, data []int32) []float32 {
	if cap(dst) < len(data) {
		dst = planepool.AcquireFloatDirty(len(data))
	} else {
		dst = dst[:len(data)]
	}
	// A shift of zero and a scale of one make the vector kernel a plain
	// conversion; its rounding mode matches Go's int-to-float conversion.
	done := 0
	if j2ksimd.HasAVX2() {
		done = j2ksimd.ConvertInt32ToFloat32(dst, data, 0, 1)
	}
	for i := done; i < len(data); i++ {
		dst[i] = float32(data[i])
	}
	return dst
}

// ConvertFloat32ToInt32 rounds irreversible samples to integers. A bitDepth of
// zero keeps the reference's scale-free finalization; a positive depth first scales
// by 1<<bitDepth, matching the HT engine's output convention.
func ConvertFloat32ToInt32(data []float32, bitDepth int) []int32 {
	result := make([]int32, len(data))
	if bitDepth == 0 {
		// roundFloat32ToNearestEven is round-half-to-even, which is what the
		// vector kernel's rounding mode does, so a scale of one reuses it.
		done := 0
		if j2ksimd.HasAVX2() {
			done = j2ksimd.RoundFloat32ToInt32(result, data, 1)
		}
		for i := done; i < len(data); i++ {
			result[i] = int32(roundFloat32ToNearestEven(data[i]))
		}
		return result
	}

	scale := float32(uint64(1) << bitDepth)
	// The vector kernel rounds with the same rule as math.RoundToEven, so the
	// tail loop below finishes whatever the kernel did not cover.
	done := 0
	if j2ksimd.HasAVX2() {
		done = j2ksimd.RoundFloat32ToInt32(result, data, scale)
	}
	for i := done; i < len(data); i++ {
		result[i] = int32(math.RoundToEven(float64(data[i] * scale)))
	}
	return result
}

func roundFloat32ToNearestEven(v float32) int64 {
	i := int64(v)
	frac := float64(v - float32(i))
	if frac < 0 {
		frac = -frac
	}
	if frac > 0.5 {
		if v >= 0 {
			return i + 1
		}
		return i - 1
	}
	if frac < 0.5 {
		return i
	}
	if i%2 == 0 {
		return i
	}
	if v >= 0 {
		return i + 1
	}
	return i - 1
}

// ConvertFloat64ToFloat32 converts a float64 slice to the irreversible sample type.
func ConvertFloat64ToFloat32(data []float64) []float32 {
	result := make([]float32, len(data))
	for i, v := range data {
		result[i] = float32(v)
	}
	return result
}

// ConvertFloat64ToInt32 converts a slice of float64 to int32 with rounding.
func ConvertFloat64ToInt32(data []float64) []int32 {
	result := make([]int32, len(data))
	for i, v := range data {
		// Round to nearest integer
		if v >= 0 {
			result[i] = int32(v + 0.5)
		} else {
			result[i] = int32(v - 0.5)
		}
	}
	return result
}
