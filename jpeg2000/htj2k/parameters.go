package htj2k

import (
	"github.com/cocosip/go-dicom-codecs/jpeg2000/internal/dicomparams"
	"github.com/cocosip/go-dicom-codecs/jpeg2000/internal/ht"
	"github.com/cocosip/go-dicom/pkg/dicom/codec"
)

const (
	paramQuality     = "quality"
	paramBlockWidth  = "blockWidth"
	paramBlockHeight = "blockHeight"
	paramNumLevels   = "numLevels"
)

// ProgressionOrder controls JPEG 2000 packet progression for HTJ2K Lossless
// RPCL (.202), matching fo-dicom.Codecs DicomHtJpeg2000Params.
type ProgressionOrder int

const (
	// ProgressionLRCP orders packets by layer, resolution, component, then precinct.
	ProgressionLRCP ProgressionOrder = iota
	// ProgressionRLCP orders packets by resolution, layer, component, then precinct.
	ProgressionRLCP
	// ProgressionRPCL orders packets by resolution, precinct, component, then layer.
	ProgressionRPCL
	// ProgressionPCRL orders packets by precinct, component, resolution, then layer.
	ProgressionPCRL
	// ProgressionCPRL orders packets by component, precinct, resolution, then layer.
	ProgressionCPRL
)

// Parameters contains parameters for HTJ2K (High-Throughput JPEG 2000) compression.
//
// The fields and methods come from the shared JPEG 2000 parameter model; the
// HTJ2K mode keeps this adapter's parameter names, defaults and validation.
type Parameters = dicomparams.Parameters[ProgressionOrder, dicomparams.HTJ2KMode]

// Ensure Parameters implements codec.Parameters
var _ codec.Parameters = (*Parameters)(nil)

// NewHTJ2KParameters creates default Parameters for HTJ2K
func NewHTJ2KParameters() *Parameters {
	return &Parameters{
		Quality:          80, // Default quality 80 for lossy
		BlockWidth:       64, // Default block width
		BlockHeight:      64, // Default block height
		NumLevels:        5,  // Match HT engine default used by fo-dicom.Codecs
		ProgressionOrder: ProgressionRPCL,
		Comment:          ht.DefaultComment(),
	}
}

// NewHTJ2KLosslessParameters creates parameters optimized for lossless encoding
func NewHTJ2KLosslessParameters() *Parameters {
	return &Parameters{
		Quality:          100, // Quality 100 for lossless
		BlockWidth:       64,
		BlockHeight:      64,
		NumLevels:        5,
		ProgressionOrder: ProgressionRPCL,
		Comment:          ht.DefaultComment(),
	}
}
