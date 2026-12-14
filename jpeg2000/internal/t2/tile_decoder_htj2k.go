package t2

import (
	"fmt"

	"github.com/cocosip/go-dicom-codecs/jpeg2000/internal/colorspace"
	"github.com/cocosip/go-dicom-codecs/jpeg2000/internal/ht/block"
	"github.com/cocosip/go-dicom-codecs/jpeg2000/internal/planepool"
	"github.com/cocosip/go-dicom-codecs/jpeg2000/internal/wavelet"
)

// newHTJ2KBlockDecoder creates the HT engine block decoder for one code-block.
func (td *TileDecoder) newHTJ2KBlockDecoder(comp *ComponentDecoder, res, band int, info cbInfo, width, height int) BlockDecoder {
	decoder := block.NewDecoder(width, height)
	decoder.SetIrreversible(td.cod.Transformation == 0)
	if bandNumbps, ok := bandNumbpsFromQCD(td.qcd, comp.numLevels, res, band); ok {
		decoder.SetCodingContext(bandNumbps, td.htj2kMissingMSBs(info, bandNumbps))
	}
	return decoder
}

func (td *TileDecoder) htj2kMissingMSBs(info cbInfo, bandNumbps int) int {
	if info.zeroBitplanesSet {
		return info.zeroBitplanes
	}
	if bandNumbps <= 0 {
		return 0
	}
	return bandNumbps - 1
}

// applyHTJ2KIDWT applies the HT engine reconstruction path.
func (td *TileDecoder) applyHTJ2KIDWT(comp *ComponentDecoder) error {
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
			floatCoeffs = td.applyHTJ2KDequantizationBySubbandFloat(comp.floatSamples, comp.coefficients, comp.width, comp.height, comp.numLevels, comp.x0, comp.y0)
			wavelet.InverseMultilevel97Float32WithParity(floatCoeffs, comp.width, comp.height, comp.numLevels, comp.x0, comp.y0, wavelet.HT97)
			comp.floatSamples = floatCoeffs
		} else {
			floatCoeffs = wavelet.ConvertInt32ToFloat32Into(comp.floatSamples, comp.coefficients)
			wavelet.InverseMultilevel97Float32WithParity(floatCoeffs, comp.width, comp.height, comp.numLevels, comp.x0, comp.y0, wavelet.HT97)
			comp.floatSamples = floatCoeffs
		}
		// The integer coefficients only fed the float conversion.
		planepool.Release(comp.coefficients)
		comp.coefficients = nil
	default:
		return fmt.Errorf("unsupported wavelet transformation type: %d", td.cod.Transformation)
	}

	return nil
}

func (td *TileDecoder) finalizeHTJ2KIrreversibleSamples(floatComponents [][]float32) [][]int32 {
	if td.cod.MultipleComponentTransform == 1 && len(floatComponents) >= 3 {
		count := min(len(floatComponents[0]), min(len(floatComponents[1]), len(floatComponents[2])))
		r := planepool.AcquireFloatDirty(count)
		g := planepool.AcquireFloatDirty(count)
		b := planepool.AcquireFloatDirty(count)
		for i := 0; i < count; i++ {
			r[i], g[i], b[i] = colorspace.ICTInverseFloat32(
				floatComponents[0][i], floatComponents[1][i], floatComponents[2][i],
			)
		}
		// The three sources only fed this loop; the pooled copies replace them.
		for i := 0; i < 3; i++ {
			planepool.ReleaseFloat(floatComponents[i])
			floatComponents[i] = nil
		}
		floatComponents[0], floatComponents[1], floatComponents[2] = r, g, b
	}

	result := make([][]int32, len(floatComponents))
	for i := range floatComponents {
		result[i] = wavelet.ConvertFloat32ToInt32(floatComponents[i], td.siz.Components[i].BitDepth())
		// Nothing reads the float plane once it is rounded to integers.
		planepool.ReleaseFloat(floatComponents[i])
		floatComponents[i] = nil
		if i < len(td.components) {
			td.components[i].floatSamples = nil
		}
	}
	return result
}

// applyHTJ2KDequantizationBySubbandFloat applies dequantization to each subband separately.
// coeffs: quantized wavelet coefficients in subband layout
// width, height: dimensions of the full image
// numLevels: number of wavelet decomposition levels
func (td *TileDecoder) applyHTJ2KDequantizationBySubbandFloat(dst []float32, coeffs []int32, width, height, numLevels, x0, y0 int) []float32 {
	if td.qcd == nil || len(td.qcd.SPqcd) == 0 {
		// No dequantization
		return wavelet.ConvertInt32ToFloat32Into(dst, coeffs)
	}

	stepSizes := td.decodeHTJ2KQuantizationSteps(numLevels)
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
			td.dequantizeSubbandFloatHTJ2K(floatCoeffs, b.offsetX, b.offsetY, b.width, b.height, width, stepSizes[subbandIdx])
		}
	}
	subbandIdx++

	// HL/LH/HH subbands from low to high resolution
	for res := 1; res <= numLevels; res++ {
		_, _, _, _, bands = bandInfosForResolution(width, height, x0, y0, numLevels, res)
		for _, b := range bands {
			if subbandIdx < len(stepSizes) && b.width > 0 && b.height > 0 {
				td.dequantizeSubbandFloatHTJ2K(floatCoeffs, b.offsetX, b.offsetY, b.width, b.height, width, stepSizes[subbandIdx])
			}
			subbandIdx++
		}
	}

	return floatCoeffs
}

// dequantizeSubbandFloatHTJ2K dequantizes a single subband.
// data: full coefficient array (float domain)
// x0, y0: top-left corner of subband
// w, h: dimensions of subband
// stride: row stride (width of full image)
// stepSize: quantization step size
func (td *TileDecoder) dequantizeSubbandFloatHTJ2K(data []float32, x0, y0, w, h, stride int, stepSize float32) {
	if stepSize <= 0 {
		return
	}
	for y := 0; y < h; y++ {
		start := (y0+y)*stride + x0
		if start < 0 || start+w > len(data) {
			// A row that runs past the plane keeps the per-sample guard; every
			// other row is resliced once so the loop below needs none.
			for x := 0; x < w; x++ {
				if idx := start + x; idx >= 0 && idx < len(data) {
					data[idx] *= stepSize
				}
			}
			continue
		}
		row := data[start : start+w]
		for x := range row {
			row[x] *= stepSize
		}
	}
}

func (td *TileDecoder) decodeHTJ2KQuantizationSteps(numLevels int) []float32 {
	if td.qcd == nil || len(td.qcd.SPqcd) == 0 {
		return nil
	}
	qType := td.qcd.QuantizationType()
	if qType != 1 && qType != 2 {
		return nil
	}

	numSubbands := 3*numLevels + 1
	steps := make([]float32, numSubbands)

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
			steps[idx] = decodeIrreversibleStep(expn, baseMant, bandForSubband(idx))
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
			steps[idx] = decodeIrreversibleStep(expn, mant, bandForSubband(idx))
		}
	}
	for idx := range steps {
		res, band := 0, 0
		if idx > 0 {
			res = (idx-1)/3 + 1
			band = (idx-1)%3 + 1
		}
		if kmax, ok := bandNumbpsFromQCD(td.qcd, numLevels, res, band); ok {
			steps[idx] /= float32(uint32(1) << uint(31-kmax))
		}
	}

	return steps
}

func bandForSubband(idx int) int {
	if idx == 0 {
		return 0
	}
	return (idx-1)%3 + 1
}

func decodeIrreversibleStep(expn, mant, band int) float32 {
	bandScale := [...]float32{1, 2, 2, 4}
	delta := float32(mant|0x800) * bandScale[band]
	delta /= float32(1 << 11)
	delta /= float32(uint32(1) << expn)
	return delta
}
