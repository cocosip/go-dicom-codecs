// Package wavelet implements discrete wavelet transforms used by JPEG 2000.
package wavelet

import (
	"math"

	"github.com/cocosip/go-dicom-codecs/jpeg2000/internal/dwt97quad"
	"github.com/cocosip/go-dicom-codecs/jpeg2000/internal/waveletcol"
)

// DWT97 implements the 9/7 irreversible wavelet transform
// Used for lossy JPEG 2000 compression
// Reference: ISO/IEC 15444-1:2019 Annex F
// The arithmetic and boundary behavior follow OpenJPH 0.30.1.

// 9/7 filter coefficients (Cohen-Daubechies-Feauveau)
const (
	// OpenJPH's default irreversible 9/7 lifting coefficients.
	alpha97 = -1.586134342 // opj_dwt_alpha
	beta97  = -0.052980118 // opj_dwt_beta
	gamma97 = 0.882911075  // opj_dwt_gamma
	delta97 = 0.443506852  // opj_dwt_delta

	K97    = 1.230174105
	invK97 = 0.812893066
)

// Forward97_1D performs the forward 9/7 wavelet transform on a 1D signal
// Separates the signal into low-pass (L) and high-pass (H) subbands
// Input: data (will be modified in-place)
// Output: first half = L (approximation), second half = H (detail)
//
// Note: Uses floating-point arithmetic (irreversible/lossy)
func Forward97_1D(data []float64) {
	Forward97_1DWithParity(data, true)
}

// Forward97_1DWithParity performs the forward 9/7 wavelet transform on a 1D signal.
// even=true means low-pass starts at even indices (cas=0). even=false means odd (cas=1).
//
// The operation order matches OpenJPH's scalar irreversible analysis transform.
func Forward97_1DWithParity(data []float64, even bool) {
	floatData := ConvertFloat64ToFloat32(data)
	Forward97_1DFloat32WithParity(floatData, even)
	for i, v := range floatData {
		data[i] = float64(v)
	}
}

// Forward97_1DFloat32WithParity performs OpenJPH's forward 9/7 transform on float32 data.
func Forward97_1DFloat32WithParity(data []float32, even bool) {
	forward97_1DFloat32(data, even, nil)
}

// forward97_1DFloat32 takes the deinterleave scratch from the caller, so a 2D
// pass reuses one buffer per line instead of allocating one per transform.
func forward97_1DFloat32(data []float32, even bool, scratch []float32) {
	width := len(data)
	if width == 1 {
		if !even {
			data[0] *= 2
		}
		return
	}
	if width == 0 {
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

	// Work directly on interleaved data, matching OpenJPH's scalar path.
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
		data[fw-1] = float32Add(data[fw-1], float32Mul(float32Add(data[fl], data[fw]), c32))
		fw += 2

		for i := int32(1); i < imax; i++ {
			data[fw-1] = float32Add(data[fw-1], float32Mul(float32Add(data[fw-2], data[fw]), c32))
			fw += 2
		}
	}

	if m < end {
		fw := fwStart + 2*m
		data[fw-1] = float32Add(data[fw-1], float32Mul(float32Mul(2, data[fw-2]), c32))
	}
}

func encodeStep1Combined97Float32(data []float32, itersC1, itersC2 int32, c1, c2 float64) {
	itersCommon := min32(itersC1, itersC2)
	c1f := float32(c1)
	c2f := float32(c2)

	var i int32
	fw := int32(0)
	for i = 0; i < itersCommon; i++ {
		data[fw] = float32Mul(data[fw], c1f)
		data[fw+1] = float32Mul(data[fw+1], c2f)
		fw += 2
	}

	if i < itersC1 {
		data[fw] = float32Mul(data[fw], c1f)
	} else if i < itersC2 {
		data[fw+1] = float32Mul(data[fw+1], c2f)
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
func Inverse97_1D(data []float64) {
	Inverse97_1DWithParity(data, true)
}

// Inverse97_1DWithParity performs the inverse 9/7 wavelet transform on a 1D signal.
// even=true means low-pass starts at even indices (cas=0). even=false means odd (cas=1).
//
// This reverses the OpenJPH forward transform with float32 operation order.
func Inverse97_1DWithParity(data []float64, even bool) {
	floatData := ConvertFloat64ToFloat32(data)
	Inverse97_1DFloat32WithParity(floatData, even)
	for i, v := range floatData {
		data[i] = float64(v)
	}
}

// Inverse97_1DFloat32WithParity performs OpenJPH's scalar irreversible 9/7
// synthesis with symmetric extension and float32 operation order.
// Inverse97_1DFloat32WithParity applies the inverse 9/7 transform to one line.
func Inverse97_1DFloat32WithParity(data []float32, even bool) {
	tmp := make([]float32, len(data))
	inverse97_1D(data, tmp, even)
}

// htInverseHighScale is the high-pass synthesis scale the scalar line transform
// computes as 1/K. The quad path shares it so both scale identically.
var htInverseHighScale = float32(1) / float32(K97)

// inverse97_1D applies the inverse 9/7 transform in place on data, using tmp
// for the final interleave. Both halves stay in data, so no per-line copies
// are made for the lifting steps or the output.
func inverse97_1D(data, tmp []float32, even bool) {
	width := len(data)
	if width == 0 {
		return
	}
	if width == 1 {
		if !even {
			data[0] *= 0.5
		}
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
	kInv := float32(1) / k
	for i := range low {
		low[i] = float32Mul(low[i], k)
	}
	for i := range high {
		high[i] = float32Mul(high[i], kInv)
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
			augmented[i] = float32Sub(augmented[i], float32Mul(coefficient, float32Add(left, right)))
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
func Forward97_2D(data []float64, width, height, stride int) {
	Forward97_2DWithParity(data, width, height, stride, true, true)
}

// Forward97_2DWithParity performs the forward 9/7 wavelet transform on a 2D image
// IMPORTANT: OpenJPH analysis produces vertical lifting results before applying
// the horizontal transform to each resulting line.
func Forward97_2DWithParity(data []float64, width, height, stride int, evenRow, evenCol bool) {
	floatData := ConvertFloat64ToFloat32(data)
	Forward97_2DFloat32WithParity(floatData, width, height, stride, evenRow, evenCol)
	for i, v := range floatData {
		data[i] = float64(v)
	}
}

// Forward97_2DFloat32WithParity performs OpenJPH's forward 9/7 transform on float32 data.
func Forward97_2DFloat32WithParity(data []float32, width, height, stride int, evenRow, evenCol bool) {
	if width <= 1 && height <= 1 {
		return
	}

	// Transform columns (vertical pass).
	if height > 1 {
		// The cas0 branch runs four columns per instruction group on a gathered
		// quad block. Every other shape keeps the scalar line loop.
		if evenCol && height > 2 {
			waveletcol.ForColumnQuads(data, width, height, stride, func(block, out []float32, quads, height int) {
				dwt97quad.Forward97Quads(block, out, quads, height)
			})
		} else {
			scratch := make([]float32, max(width, height))
			waveletcol.ForColumns(data, width, height, stride, func(line []float32) {
				forward97_1DFloat32(line, evenCol, scratch)
			})
		}
	}

	// Transform rows (horizontal pass); rows are contiguous, so they are
	// transformed in place instead of through a gather/scatter copy.
	if width > 1 {
		scratch := make([]float32, width)
		for y := 0; y < height; y++ {
			forward97_1DFloat32(data[y*stride:y*stride+width], evenRow, scratch)
		}
	}
}

// Inverse97_2D performs the inverse 9/7 wavelet transform on a 2D image
func Inverse97_2D(data []float64, width, height, stride int) {
	Inverse97_2DWithParity(data, width, height, stride, true, true)
}

// Inverse97_2DWithParity performs the inverse 9/7 wavelet transform on a 2D image
// IMPORTANT: Inverse order - HORIZONTAL (rows) first, then VERTICAL (columns).
func Inverse97_2DWithParity(data []float64, width, height, stride int, evenRow, evenCol bool) {
	floatData := ConvertFloat64ToFloat32(data)
	Inverse97_2DFloat32WithParity(floatData, width, height, stride, evenRow, evenCol)
	for i, v := range floatData {
		data[i] = float64(v)
	}
}

// ForwardMultilevel97 performs multilevel 9/7 wavelet decomposition
func ForwardMultilevel97(data []float64, width, height, levels int) {
	ForwardMultilevel97WithParity(data, width, height, levels, 0, 0)
}

// ForwardMultilevel97WithParity performs multilevel 9/7 wavelet decomposition with origin parity
func ForwardMultilevel97WithParity(data []float64, width, height, levels int, x0, y0 int) {
	floatData := ConvertFloat64ToFloat32(data)
	ForwardMultilevel97Float32WithParity(floatData, width, height, levels, x0, y0)
	for i, v := range floatData {
		data[i] = float64(v)
	}
}

// Inverse97_2DFloat32WithParity applies OpenJPH synthesis in horizontal then
// vertical order.
// Inverse97_2DFloat32WithParity runs the inverse 9/7 transform over the rows
// and then the columns, allocating the line scratch once per pass.
func Inverse97_2DFloat32WithParity(data []float32, width, height, stride int, evenRow, evenCol bool) {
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
			inverse97_1D(data[y*stride:y*stride+width], tmp[:width], evenRow)
		}
	}

	if height > 1 {
		// The cas0 branch runs four columns per instruction group on a gathered
		// quad block. Every other shape keeps the scalar line loop.
		if evenCol && height > 2 {
			waveletcol.ForColumnQuads(data, width, height, stride, func(block, out []float32, quads, height int) {
				dwt97quad.Inverse97Quads(block, out, quads, height, float32(K97), htInverseHighScale)
			})
		} else {
			waveletcol.ForColumns(data, width, height, stride, func(line []float32) {
				inverse97_1D(line, tmp[:height], evenCol)
			})
		}
	}
}

// ForwardMultilevel97Float32WithParity performs OpenJPH's multilevel 9/7 decomposition.
func ForwardMultilevel97Float32WithParity(data []float32, width, height, levels int, x0, y0 int) {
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

		Forward97_2DFloat32WithParity(data, curWidth, curHeight, originalStride, evenRow, evenCol)

		curWidth, curHeight, curX0, curY0 = nextLowpassWindow(curWidth, curHeight, curX0, curY0)
	}
}

// InverseMultilevel97 performs multilevel 9/7 wavelet reconstruction
func InverseMultilevel97(data []float64, width, height, levels int) {
	InverseMultilevel97WithParity(data, width, height, levels, 0, 0)
}

// InverseMultilevel97WithParity performs multilevel 9/7 wavelet reconstruction with origin parity
func InverseMultilevel97WithParity(data []float64, width, height, levels int, x0, y0 int) {
	floatData := ConvertFloat64ToFloat32(data)
	InverseMultilevel97Float32WithParity(floatData, width, height, levels, x0, y0)
	for i, v := range floatData {
		data[i] = float64(v)
	}
}

// InverseMultilevel97Float32WithParity reconstructs OpenJPH irreversible
// decoder samples from dequantized float32 subbands.
func InverseMultilevel97Float32WithParity(data []float32, width, height, levels int, x0, y0 int) {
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

		Inverse97_2DFloat32WithParity(data, curWidth, curHeight, originalStride, evenRow, evenCol)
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

// ConvertInt32ToFloat32 converts a slice of int32 to OpenJPEG's irreversible sample type.
func ConvertInt32ToFloat32(data []int32) []float32 {
	result := make([]float32, len(data))
	for i, v := range data {
		result[i] = float32(v)
	}
	return result
}

// ConvertFloat32ToInt32 mirrors the x64 OpenJPH irreversible output
// conversion from normalized float samples to centered integer samples.
func ConvertFloat32ToInt32(data []float32, bitDepth int) []int32 {
	result := make([]int32, len(data))
	scale := float32(uint64(1) << bitDepth)
	for i, v := range data {
		scaled := v * scale
		result[i] = int32(math.RoundToEven(float64(scaled)))
	}
	return result
}

// ConvertFloat64ToFloat32 converts a float64 slice to OpenJPEG's irreversible sample type.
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
