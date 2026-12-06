package lossless

import (
	"github.com/cocosip/go-dicom-codecs/jpeg2000"
	"github.com/cocosip/go-dicom-codecs/jpeg2000/internal/dicomparams"
	"github.com/cocosip/go-dicom/pkg/dicom/codec"
)

// JPEG2000LosslessParameters contains parameters for JPEG 2000 Lossless compression.
//
// The fields and methods come from the shared JPEG 2000 parameter model; the
// Lossless mode keeps this adapter's parameter names, defaults and validation.
type JPEG2000LosslessParameters = dicomparams.Parameters[uint8, dicomparams.LosslessMode]

// Ensure JPEG2000LosslessParameters implements codec.Parameters
var _ codec.Parameters = (*JPEG2000LosslessParameters)(nil)

// NewLosslessParameters creates a new JPEG2000LosslessParameters with default values
func NewLosslessParameters() *JPEG2000LosslessParameters {
	return &JPEG2000LosslessParameters{
		NumLevels:           5, // Default 5 decomposition levels (recommended)
		AllowMCT:            true,
		Rate:                0, // No rate target: a lossless codestream needs no truncation
		RateLevels:          dicomparams.DefaultRateLevels(),
		ProgressionOrder:    0, // LRCP
		NumLayers:           1, // Single layer by default
		TargetRatio:         0, // No target ratio
		UsePCRDOpt:          false,
		AppendLosslessLayer: false,
		Comment:             jpeg2000.DefaultComment(),
	}
}
