package t2

import (
	"fmt"
	"math"

	"github.com/cocosip/go-dicom-codecs/jpeg2000/internal/classic/t1"
	"github.com/cocosip/go-dicom-codecs/jpeg2000/internal/colorspace"
	"github.com/cocosip/go-dicom-codecs/jpeg2000/internal/planepool"
	"github.com/cocosip/go-dicom-codecs/jpeg2000/internal/wavelet"
)

// newClassicBlockDecoder reuses one EBCOT decoder across every block of the
// tile: its padded coefficient and flag buffers are kept, which keeps a 30 KB
// allocation and its garbage out of the per-block path.
func (td *TileDecoder) newClassicBlockDecoder(cur BlockDecoder, width, height, band int) BlockDecoder {
	decoder, _ := cur.(*t1.Decoder)
	if decoder == nil {
		decoder = t1.NewT1Decoder(width, height, int(td.cod.CodeBlockStyle))
		decoder.SetReconstruction(true)
	} else {
		decoder.Reset(width, height)
	}
	decoder.SetOrientation(band)
	return decoder
}

// applyClassicIDWT applies the reference reconstruction path.
func (td *TileDecoder) applyClassicIDWT(comp *ComponentDecoder) error {
	if comp.numLevels == 0 {
		// No wavelet transform - coefficients are samples
		comp.samples = comp.coefficients
		return nil
	}

	switch td.cod.Transformation {
	case 1:
		// 5/3 reversible wavelet (lossless). The transform runs in place, so the
		// coefficient layout becomes the samples and no second frame is allocated.
		comp.samples = comp.coefficients
		comp.coefficients = nil
		wavelet.InverseMultilevelWithParity(comp.samples, comp.width, comp.height, comp.numLevels, comp.x0, comp.y0)
	case 0:
		// 9/7 irreversible wavelet (lossy)
		var floatCoeffs []float32
		qType := 0
		if td.qcd != nil {
			qType = td.qcd.QuantizationType()
		}
		if qType == 1 || qType == 2 {
			bitDepth := td.siz.Components[comp.componentIdx].BitDepth()
			floatCoeffs = td.applyDequantizationBySubbandFloat(comp.floatSamples, comp.coefficients, comp.width, comp.height, comp.numLevels, bitDepth, comp.x0, comp.y0)
		} else {
			floatCoeffs = wavelet.ConvertInt32ToFloat32Into(comp.floatSamples, comp.coefficients)
		}
		wavelet.InverseMultilevel97Float32WithParity(floatCoeffs, comp.width, comp.height, comp.numLevels, comp.x0, comp.y0, wavelet.Reference97)
		// Keep the float32 samples: the inverse ICT runs on them before the one
		// rounding step, matching tcd_mct_decode then tcd_dc_level_shift_decode.
		comp.floatSamples = floatCoeffs
		planepool.Release(comp.coefficients)
		comp.coefficients = nil
	default:
		return fmt.Errorf("unsupported wavelet transformation type: %d", td.cod.Transformation)
	}

	return nil
}

// finalizeClassicIrreversibleSamples applies the standard inverse ICT to the
// float32 samples, as tcd_mct_decode does, and only then rounds them to
// integers with lrintf semantics. Both steps happen per tile in the
// reference.
func (td *TileDecoder) finalizeClassicIrreversibleSamples(floats [][]float32) [][]int32 {
	if td.standardMCT && td.cod.MultipleComponentTransform == 1 && len(floats) == 3 &&
		floats[0] != nil && floats[1] != nil && floats[2] != nil &&
		td.components[0].width == td.components[1].width && td.components[0].width == td.components[2].width &&
		td.components[0].height == td.components[1].height && td.components[0].height == td.components[2].height {
		colorspace.ApplyInverseICTToFloatComponents(floats[0], floats[1], floats[2])
		td.standardMCTApplied = true
	}

	result := make([][]int32, len(floats))
	for i := range floats {
		if floats[i] != nil {
			result[i] = wavelet.ConvertFloat32ToInt32(floats[i], 0)
			// Nothing reads the float plane once it is rounded to integers.
			planepool.ReleaseFloat(floats[i])
			floats[i] = nil
			if i < len(td.components) {
				td.components[i].floatSamples = nil
			}
		} else {
			result[i] = td.components[i].samples
		}
	}
	return result
}

// applyDequantizationBySubbandFloat applies dequantization to each subband separately.
// coeffs: quantized wavelet coefficients in subband layout
// width, height: dimensions of the full image
// numLevels: number of wavelet decomposition levels
func (td *TileDecoder) applyDequantizationBySubbandFloat(dst []float32, coeffs []int32, width, height, numLevels, bitDepth, x0, y0 int) []float32 {
	if td.qcd == nil || len(td.qcd.SPqcd) == 0 {
		// No dequantization
		return wavelet.ConvertInt32ToFloat32Into(dst, coeffs)
	}

	stepSizes := td.decodeQuantizationSteps(numLevels, bitDepth)
	if len(stepSizes) == 0 {
		return wavelet.ConvertInt32ToFloat32Into(dst, coeffs)
	}

	floatCoeffs := wavelet.ConvertInt32ToFloat32Into(dst, coeffs)

	subbandIdx := 0

	// LL subband (resolution 0)
	_, _, _, _, bands := bandInfosForResolution(width, height, x0, y0, numLevels, 0)
	if len(bands) > 0 && subbandIdx < len(stepSizes) {
		b := bands[0]
		if b.width > 0 && b.height > 0 {
			td.dequantizeSubbandFloat(floatCoeffs, b.offsetX, b.offsetY, b.width, b.height, width, stepSizes[subbandIdx])
		}
	}
	subbandIdx++

	// HL/LH/HH subbands from low to high resolution
	for res := 1; res <= numLevels; res++ {
		_, _, _, _, bands = bandInfosForResolution(width, height, x0, y0, numLevels, res)
		for _, b := range bands {
			if subbandIdx < len(stepSizes) && b.width > 0 && b.height > 0 {
				td.dequantizeSubbandFloat(floatCoeffs, b.offsetX, b.offsetY, b.width, b.height, width, stepSizes[subbandIdx])
			}
			subbandIdx++
		}
	}

	return floatCoeffs
}

// dequantizeSubbandFloat dequantizes a single subband.
// data: full coefficient array (float domain)
// x0, y0: top-left corner of subband
// w, h: dimensions of subband
// stride: row stride (width of full image)
// stepSize: quantization step size
func (td *TileDecoder) dequantizeSubbandFloat(data []float32, x0, y0, w, h, stride int, stepSize float64) {
	if stepSize <= 0 {
		return
	}
	scale := float32(0.5 * stepSize)

	for y := 0; y < h; y++ {
		start := (y0+y)*stride + x0
		if start < 0 || start+w > len(data) {
			// A row that runs past the plane keeps the per-sample guard; every
			// other row is resliced once so the loop below needs none.
			for x := 0; x < w; x++ {
				if idx := start + x; idx >= 0 && idx < len(data) {
					data[idx] *= scale
				}
			}
			continue
		}
		row := data[start : start+w]
		for x := range row {
			row[x] *= scale
		}
	}
}

func normalizeReversibleT1Coefficients(coeffs []int32) {
	for i := range coeffs {
		coeffs[i] /= 2
	}
}

func (td *TileDecoder) decodeQuantizationSteps(numLevels, bitDepth int) []float64 {
	if td.qcd == nil || len(td.qcd.SPqcd) == 0 {
		return nil
	}
	qType := td.qcd.QuantizationType()
	if qType != 1 && qType != 2 {
		return nil
	}

	numSubbands := 3*numLevels + 1
	steps := make([]float64, numSubbands)

	switch qType {
	case 1:
		if len(td.qcd.SPqcd) < 2 {
			return nil
		}
		encoded := uint16(td.qcd.SPqcd[0])<<8 | uint16(td.qcd.SPqcd[1])
		baseExpn := int((encoded >> 11) & 0x1f)
		baseMant := int(encoded & 0x7ff)
		for idx := 0; idx < numSubbands; idx++ {
			expn := baseExpn
			if idx > 0 {
				expn -= (idx - 1) / 3
				if expn < 0 {
					expn = 0
				}
			}
			log2Gain := td.log2GainForSubband(idx)
			steps[idx] = decodeQuantStep(expn, baseMant, bitDepth, log2Gain)
		}
	case 2:
		maxBands := len(td.qcd.SPqcd) / 2
		if maxBands == 0 {
			return nil
		}
		if maxBands < numSubbands {
			numSubbands = maxBands
			steps = steps[:numSubbands]
		}
		for idx := 0; idx < numSubbands; idx++ {
			offset := idx * 2
			encoded := uint16(td.qcd.SPqcd[offset])<<8 | uint16(td.qcd.SPqcd[offset+1])
			expn := int((encoded >> 11) & 0x1f)
			mant := int(encoded & 0x7ff)
			log2Gain := td.log2GainForSubband(idx)
			steps[idx] = decodeQuantStep(expn, mant, bitDepth, log2Gain)
		}
	}

	return steps
}

func (td *TileDecoder) log2GainForSubband(idx int) int {
	if td.cod.Transformation == 0 {
		return 0
	}
	if idx == 0 {
		return 0
	}
	orient := (idx-1)%3 + 1
	if orient == 3 {
		return 2
	}
	return 1
}

func decodeQuantStep(expn, mant, bitDepth, log2Gain int) float64 {
	rb := bitDepth + log2Gain
	return math.Ldexp(1.0+float64(mant)/2048.0, rb-expn)
}
