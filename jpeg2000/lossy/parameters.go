package lossy

import (
	"github.com/cocosip/go-dicom-codecs/jpeg2000"
	"github.com/cocosip/go-dicom-codecs/jpeg2000/internal/dicomparams"
	"github.com/cocosip/go-dicom/pkg/dicom/codec"
)

// JPEG2000LossyParameters contains parameters for JPEG 2000 lossy compression.
//
// The fields and methods come from the shared JPEG 2000 parameter model; the
// Lossy mode keeps this adapter's parameter names, defaults and validation.
type JPEG2000LossyParameters = dicomparams.Parameters[uint8, dicomparams.LossyMode]

// Ensure JPEG2000LossyParameters implements codec.Parameters
var _ codec.Parameters = (*JPEG2000LossyParameters)(nil)

// NewLossyParameters creates a new JPEG2000LossyParameters with default values.
func NewLossyParameters() *JPEG2000LossyParameters {
	return &JPEG2000LossyParameters{
		Irreversible:                      true,
		Rate:                              16,
		RateLevels:                        dicomparams.DefaultRateLevels(),
		IsVerbose:                         false,
		AllowMCT:                          true,
		UpdatePhotometricInterpretation:   true,
		EncodeSignedPixelValuesAsUnsigned: false,
		NumLevels:                         5, // Default 5 decomposition levels
		NumLayers:                         1,
		TargetRatio:                       0,
		QuantStepScale:                    1.0,
		SubbandSteps:                      nil,
		Comment:                           jpeg2000.DefaultComment(),
	}
}
