package dicomcodec

import (
	"github.com/cocosip/go-dicom-codecs/jpeg2000"
)

// parameterGetter is the read side of the generic parameter bag.
type parameterGetter interface {
	GetParameter(name string) interface{}
}

// ApplyMCTParams copies custom multi-component transform parameters from the
// generic parameter bag into the encoder parameters.
func ApplyMCTParams(encParams *jpeg2000.EncodeParams, getter parameterGetter) {
	if v := getter.GetParameter("mctMatrix"); v != nil {
		if m, ok := v.([][]float64); ok {
			encParams.MCTMatrix = m
		}
	}
	if v := getter.GetParameter("inverseMctMatrix"); v != nil {
		if m, ok := v.([][]float64); ok {
			encParams.InverseMCTMatrix = m
		}
	}
	if v := getter.GetParameter("mctOffsets"); v != nil {
		if m, ok := v.([]int32); ok {
			encParams.MCTOffsets = m
		}
	}
	if v := getter.GetParameter("mctNormScale"); v != nil {
		switch x := v.(type) {
		case float64:
			encParams.MCTNormScale = x
		case float32:
			encParams.MCTNormScale = float64(x)
		}
	}
	if v := getter.GetParameter("mctAssocType"); v != nil {
		if t, ok := v.(uint8); ok {
			encParams.MCTAssocType = t
		}
	}
	if v := getter.GetParameter("mctMatrixElementType"); v != nil {
		if t, ok := v.(uint8); ok {
			encParams.MCTMatrixElementType = t
		}
	}
	if v := getter.GetParameter("mcoPrecision"); v != nil {
		if t, ok := v.(uint8); ok {
			encParams.MCOPrecision = t
		}
	}
	if v := getter.GetParameter("mcoRecordOrder"); v != nil {
		if arr, ok := v.([]uint8); ok {
			encParams.MCORecordOrder = arr
		}
	}
	if v := getter.GetParameter("mctBindings"); v != nil {
		if arr, ok := v.([]jpeg2000.MCTBindingParams); ok {
			encParams.MCTBindings = arr
		}
	}
}
