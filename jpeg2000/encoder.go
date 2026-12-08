package jpeg2000

import (
	"github.com/cocosip/go-dicom-codecs/jpeg2000/internal/classic"
	j2kparams "github.com/cocosip/go-dicom-codecs/jpeg2000/internal/params"
)

// EncodeParams configures classic JPEG 2000 encoding.
type EncodeParams = j2kparams.EncodeParams

// DefaultComment returns the COM marker text used when no comment is set.
func DefaultComment() string { return classic.DefaultComment() }

// MCTBindingParams configures a multi-component transform binding.
type MCTBindingParams = j2kparams.MCTBindingParams

// Encoder encodes classic JPEG 2000 codestreams with the reference engine.
type Encoder = classic.Encoder

// DefaultEncodeParams returns the default classic JPEG 2000 encoder parameters.
func DefaultEncodeParams(width, height, components, bitDepth int, isSigned bool) *EncodeParams {
	return classic.DefaultEncodeParams(width, height, components, bitDepth, isSigned)
}

// NewEncoder creates a classic JPEG 2000 encoder.
func NewEncoder(params *EncodeParams) *Encoder {
	return classic.NewEncoder(params)
}

// MCTBindingBuilder builds Part 2 multi-component transform bindings.
type MCTBindingBuilder = j2kparams.MCTBindingBuilder

// NewMCTBinding creates a multi-component transform binding builder.
func NewMCTBinding() *MCTBindingBuilder {
	return j2kparams.NewMCTBinding()
}

// ROIParams configures a rectangular region of interest.
type ROIParams = j2kparams.ROIParams

// ROIStyle identifies a JPEG 2000 region-of-interest coding style.
type ROIStyle = j2kparams.ROIStyle

// ROIShape identifies a supported region-of-interest shape.
type ROIShape = j2kparams.ROIShape

// RoiRect describes a region-of-interest rectangle.
type RoiRect = j2kparams.RoiRect

// ROIRegion describes one configured region of interest.
type ROIRegion = j2kparams.ROIRegion

// ROIConfig configures region-of-interest encoding.
type ROIConfig = j2kparams.ROIConfig

// Point is a two-dimensional integer point used by ROI polygons.
type Point = j2kparams.Point

// ROI style and shape constants mirror the classic reference engine.
const (
	ROIStyleMaxShift       = j2kparams.ROIStyleMaxShift
	ROIStyleGeneralScaling = j2kparams.ROIStyleGeneralScaling
	ROIShapeRectangle      = j2kparams.ROIShapeRectangle
	ROIShapePolygon        = j2kparams.ROIShapePolygon
	ROIShapeMask           = j2kparams.ROIShapeMask
)
