package classic

import (
	"bytes"
	"encoding/binary"
	"fmt"
	j2kparams "github.com/cocosip/go-dicom-codecs/jpeg2000/internal/params"
	"math"
	"sync"

	"github.com/cocosip/go-dicom-codecs/internal/version"
	"github.com/cocosip/go-dicom-codecs/jpeg2000/internal/classic/t1"
	j2kstream "github.com/cocosip/go-dicom-codecs/jpeg2000/internal/codestream"
	"github.com/cocosip/go-dicom-codecs/jpeg2000/internal/colorspace"
	"github.com/cocosip/go-dicom-codecs/jpeg2000/internal/common/codestream"
	"github.com/cocosip/go-dicom-codecs/jpeg2000/internal/planepool"
	"github.com/cocosip/go-dicom-codecs/jpeg2000/internal/quant"
	"github.com/cocosip/go-dicom-codecs/jpeg2000/internal/rd"
	"github.com/cocosip/go-dicom-codecs/jpeg2000/internal/t2"
	"github.com/cocosip/go-dicom-codecs/jpeg2000/internal/wavelet"
)

type blockEncoder interface {
	Encode(coeffs []int32, numPasses int, roiShift int) ([]byte, error)
}

// blockEncoderPool recycles tier-1 block encoders. Each one owns a coefficient
// and a flag block that the encoder clears on reuse, so a tile's code blocks
// share a handful of buffers instead of allocating a pair per block.
var blockEncoderPool sync.Pool

// releaseBlockEncoder returns a block encoder to the pool once its output has
// been collected.
func releaseBlockEncoder(enc blockEncoder) {
	if te, ok := enc.(*t1.Encoder); ok {
		blockEncoderPool.Put(te)
	}
}

// DefaultEncodeParams returns default encoding parameters for lossless encoding
func DefaultEncodeParams(width, height, components, bitDepth int, isSigned bool) *j2kparams.EncodeParams {
	return &j2kparams.EncodeParams{
		Width:               width,
		Height:              height,
		Components:          components,
		BitDepth:            bitDepth,
		IsSigned:            isSigned,
		TileWidth:           0, // Single tile
		TileHeight:          0, // Single tile
		NumLevels:           5, // 5 DWT levels
		Lossless:            true,
		Quality:             80, // Default quality for lossy mode
		CodeBlockWidth:      64,
		CodeBlockHeight:     64,
		PrecinctWidth:       0, // Default (2^15)
		PrecinctHeight:      0, // Default (2^15)
		TargetRatio:         0,
		ProgressionOrder:    0, // LRCP
		NumLayers:           1,
		LayerRates:          nil,
		UsePCRDOpt:          false,
		LayerBudgetStrategy: "EXPONENTIAL",
		LambdaTolerance:     0.01,
		AppendLosslessLayer: false,
		Comment:             DefaultComment(),
		ROI:                 nil,
		EnableMCT:           true,
	}
}

// Encoder implements JPEG 2000 encoding
type Encoder struct {
	params              *j2kparams.EncodeParams
	data                [][]int32 // [component][pixel]
	irreversibleMCTData [][]float32
	roiShifts           []int
	RoiRects            [][]j2kparams.RoiRect // per-component rectangles
	roiStyles           []byte                // per-component Srgn value: 0=MaxShift, 1=GeneralScaling
	roiMasks            []*j2kparams.Mask     // per-component ROI mask (full-res)
	qcdReady            bool
	qcdStyle            int
	qcdGuard            int
	qcdExpn             []int
	qcdSteps            []uint16
	mainHeaderBytes     int
	numTiles            int
	planesPooled        bool // data holds planes borrowed from planepool
	quantizedPooled     bool // the irreversible quantized tile planes are borrowed from planepool
}

// classicPlan is the baseline JPEG 2000 variation of the shared codestream
// syntax: no Rsiz capability, cblksty 0, the reference colour transform rule
// and the baseline subband mapping.
var classicPlan = j2kstream.Plan{
	RSIZ:           0,
	CodeBlockStyle: 0,
	ColorTransform: func(p *j2kparams.EncodeParams) bool {
		return p.EnableMCT && (len(p.MCTBindings) > 0 || (p.MCTMatrix != nil && len(p.MCTMatrix) == p.Components) || p.Components >= 3)
	},
	SubbandIndex: j2kstream.SubbandIndex,
}

// header returns the shared marker-writer state for this encoder.
func (e *Encoder) header() j2kstream.Header {
	return j2kstream.Header{
		Params:       e.params,
		ROIShifts:    e.roiShifts,
		ROIStyles:    e.roiStyles,
		Plan:         classicPlan,
		Quantization: e.quantizationInfo,
	}
}

// tilePlan returns the shared tile-part assembly state for this encoder.
func (e *Encoder) tilePlan() j2kstream.TilePlan {
	return j2kstream.TilePlan{
		Header:         e.header(),
		RateControlled: e.rateControlled,
		OriginalBytes: func() int {
			p := e.params
			return p.Width * p.Height * p.Components * ((p.BitDepth + 7) / 8)
		},
		Transform:                 e.transformTile,
		BuildPacketEncoder:        e.buildTilePacketEncoder,
		Release:                   e.releaseQuantizedData,
		ApplyGlobalRateDistortion: e.applyRateDistortionGlobal,
		PacketsToBytes:            e.packetsToBytes,
		WriteTile:                 e.writeTile,
	}
}

// NewEncoder creates a new JPEG 2000 encoder
func NewEncoder(params *j2kparams.EncodeParams) *Encoder {
	return &Encoder{
		params: params,
	}
}

// Encode encodes pixel data to JPEG 2000 format
// pixelData: raw pixel data (interleaved for multi-component, planar format as [][]int32 also supported)
func (e *Encoder) Encode(pixelData []byte) ([]byte, error) {
	// Validate parameters
	if err := e.validateParams(); err != nil {
		return nil, fmt.Errorf("invalid encoding parameters: %w", err)
	}

	// Convert pixel data to component arrays
	if err := e.convertPixelData(pixelData); err != nil {
		return nil, fmt.Errorf("failed to convert pixel data: %w", err)
	}
	defer e.releaseComponentPlanes()

	// Apply DC level shift BEFORE MCT (to match reference order)
	// reference: DC shift -> MCT -> DWT -> T1
	e.applyDCLevelShift()
	e.irreversibleMCTData = nil

	if e.params.EnableMCT {
		if len(e.params.MCTBindings) > 0 {
			e.applyMCTBindings()
		} else if e.params.MCTMatrix != nil && len(e.params.MCTMatrix) == e.params.Components {
			e.applyCustomMCT()
		} else if e.params.Components == 3 {
			if e.params.Lossless {
				colorspace.RCTForwardInPlace(e.data[0], e.data[1], e.data[2])
			} else {
				e.irreversibleMCTData = e.applyIrreversibleMCT()
			}
		}
	}

	// Build codestream
	codestream, err := e.buildCodestream()
	if err != nil {
		return nil, fmt.Errorf("failed to build codestream: %w", err)
	}

	return codestream, nil
}

// EncodeComponents encodes component data directly (for testing)
func (e *Encoder) EncodeComponents(componentData [][]int32) ([]byte, error) {
	// Validate parameters
	if err := e.validateParams(); err != nil {
		return nil, fmt.Errorf("invalid encoding parameters: %w", err)
	}

	// Validate component data
	if len(componentData) != e.params.Components {
		return nil, fmt.Errorf("expected %d components, got %d", e.params.Components, len(componentData))
	}

	expectedSize := e.params.Width * e.params.Height
	for i, comp := range componentData {
		if len(comp) != expectedSize {
			return nil, fmt.Errorf("component %d: expected %d pixels, got %d", i, expectedSize, len(comp))
		}
	}

	// Copy component data (we need to modify it for DC level shift)
	e.data = make([][]int32, len(componentData))
	for i := range componentData {
		e.data[i] = make([]int32, len(componentData[i]))
		copy(e.data[i], componentData[i])
	}

	// Apply DC level shift BEFORE MCT (to match reference order)
	// reference: DC shift -> MCT -> DWT -> T1
	e.applyDCLevelShift()
	e.irreversibleMCTData = nil

	if e.params.EnableMCT {
		if len(e.params.MCTBindings) > 0 {
			e.applyMCTBindings()
		} else if e.params.MCTMatrix != nil && len(e.params.MCTMatrix) == e.params.Components {
			e.applyCustomMCT()
		} else if e.params.Components == 3 {
			if e.params.Lossless {
				colorspace.RCTForwardInPlace(e.data[0], e.data[1], e.data[2])
			} else {
				e.irreversibleMCTData = e.applyIrreversibleMCT()
			}
		}
	}

	// Build codestream
	codestream, err := e.buildCodestream()
	if err != nil {
		return nil, fmt.Errorf("failed to build codestream: %w", err)
	}

	return codestream, nil
}

// applyReferenceIrreversibleMCT keeps the irreversible ICT result in float32,
// matching tcd_dc_level_shift_encode and mct_encode_real.
func (e *Encoder) applyIrreversibleMCT() [][]float32 {
	r := wavelet.ConvertInt32ToFloat32(e.data[0])
	g := wavelet.ConvertInt32ToFloat32(e.data[1])
	b := wavelet.ConvertInt32ToFloat32(e.data[2])
	colorspace.ApplyICTForwardFloat32Reference(r, g, b)
	return [][]float32{r, g, b}
}

// validateParams validates encoding parameters
func (e *Encoder) validateParams() error {
	p := e.params

	if p.Width <= 0 || p.Height <= 0 {
		return fmt.Errorf("invalid dimensions: %dx%d", p.Width, p.Height)
	}

	if p.Components <= 0 || p.Components > 4 {
		return fmt.Errorf("invalid number of components: %d (must be 1-4)", p.Components)
	}

	if p.BitDepth < 1 || p.BitDepth > 16 {
		return fmt.Errorf("invalid bit depth: %d (must be 1-16)", p.BitDepth)
	}

	if p.NumLevels < 0 || p.NumLevels > 6 {
		return fmt.Errorf("invalid decomposition levels: %d (must be 0-6)", p.NumLevels)
	}

	if p.CodeBlockWidth < 4 || p.CodeBlockWidth > 1024 || !isPowerOfTwo(p.CodeBlockWidth) {
		return fmt.Errorf("invalid code-block width: %d (must be power of 2, 4-1024)", p.CodeBlockWidth)
	}

	if p.CodeBlockHeight < 4 || p.CodeBlockHeight > 1024 || !isPowerOfTwo(p.CodeBlockHeight) {
		return fmt.Errorf("invalid code-block height: %d (must be power of 2, 4-1024)", p.CodeBlockHeight)
	}

	if p.NumLayers < 1 {
		return fmt.Errorf("invalid number of layers: %d (must be > 0)", p.NumLayers)
	}

	if p.ROIConfig != nil && !p.ROIConfig.IsEmpty() {
		if err := p.ROIConfig.Validate(p.Width, p.Height); err != nil {
			return fmt.Errorf("invalid ROIConfig: %w", err)
		}
	}

	if p.ROI != nil {
		if !p.ROI.IsValid(p.Width, p.Height) {
			return fmt.Errorf("invalid ROI parameters: %+v", *p.ROI)
		}
		if p.ROI.Shift > 255 {
			return fmt.Errorf("invalid ROI shift: %d (must be <=255)", p.ROI.Shift)
		}
	}

	return nil
}

// convertPixelData converts byte array to component arrays
// releaseComponentPlanes hands the borrowed component planes back to the pool
// and drops the encoder's references, so a later read cannot see recycled
// memory.
func (e *Encoder) releaseComponentPlanes() {
	if !e.planesPooled {
		return
	}
	for i := range e.data {
		planepool.Release(e.data[i])
	}
	e.data = nil
	e.planesPooled = false
}

// releaseQuantizedData hands the irreversible quantized tile planes back once
// their code blocks have been copied into packets.
func (e *Encoder) releaseQuantizedData(planes [][]int32) {
	if !e.quantizedPooled {
		return
	}
	for _, plane := range planes {
		planepool.Release(plane)
	}
	e.quantizedPooled = false
}

func (e *Encoder) convertPixelData(pixelData []byte) error {
	p := e.params
	numPixels := p.Width * p.Height
	expectedBytes := numPixels * p.Components * ((p.BitDepth + 7) / 8)

	if len(pixelData) < expectedBytes {
		return fmt.Errorf("insufficient pixel data: got %d bytes, need %d", len(pixelData), expectedBytes)
	}

	// Initialize component arrays. Every sample is rewritten below, so the planes
	// come from the scratch pool instead of the heap.
	e.data = make([][]int32, p.Components)
	for i := range e.data {
		e.data[i] = planepool.AcquireDirty(numPixels)
	}
	e.planesPooled = true

	// Convert one component at a time. The plane and the signedness test move
	// out of the sample loop, so the common unsigned planes run as a flat copy
	// with the depth conversion only.
	components := p.Components
	if p.BitDepth <= 8 {
		for c := 0; c < components; c++ {
			plane := e.data[c]
			if p.IsSigned {
				for i := 0; i < numPixels; i++ {
					val := int32(pixelData[i*components+c])
					if val >= 128 {
						val -= 256
					}
					plane[i] = val
				}
				continue
			}
			for i := 0; i < numPixels; i++ {
				plane[i] = int32(pixelData[i*components+c])
			}
		}
		return nil
	}

	wrap := int32(1) << uint(p.BitDepth)
	sign := int32(1) << uint(p.BitDepth-1)
	for c := 0; c < components; c++ {
		plane := e.data[c]
		if p.IsSigned {
			for i := 0; i < numPixels; i++ {
				idx := (i*components + c) * 2
				val := int32(pixelData[idx]) | (int32(pixelData[idx+1]) << 8)
				if val >= sign {
					val -= wrap
				}
				plane[i] = val
			}
			continue
		}
		for i := 0; i < numPixels; i++ {
			idx := (i*components + c) * 2
			plane[i] = int32(pixelData[idx]) | (int32(pixelData[idx+1]) << 8)
		}
	}

	return nil
}

// buildCodestream builds the JPEG 2000 codestream
func (e *Encoder) buildCodestream() ([]byte, error) {
	// Resolve ROI (supports legacy ROI and ROIConfig)
	if err := e.resolveROI(); err != nil {
		return nil, fmt.Errorf("failed to resolve ROI: %w", err)
	}

	buf := &bytes.Buffer{}

	// SOC through MCT/MCC. The segment order is shared with the HTJ2K writer.
	if err := j2kstream.WriteMainHeader(buf, e.header()); err != nil {
		return nil, err
	}

	e.mainHeaderBytes = buf.Len()

	if err := e.writeTiles(buf); err != nil {
		return nil, fmt.Errorf("failed to write tiles: %w", err)
	}

	// Write EOC (End of Codestream)
	if err := binary.Write(buf, binary.BigEndian, codestream.MarkerEOC); err != nil {
		return nil, err
	}

	return buf.Bytes(), nil
}

// applyCustomMCT applies a custom multi-component transform from params.MCTMatrix
func (e *Encoder) applyCustomMCT() {
	p := e.params
	if p.MCTMatrix == nil || len(p.MCTMatrix) != p.Components {
		return
	}
	width := p.Width
	height := p.Height
	n := width * height
	comps := p.Components
	out := make([][]int32, comps)
	for c := 0; c < comps; c++ {
		out[c] = make([]int32, n)
	}
	if p.MCTOffsets != nil && len(p.MCTOffsets) == comps {
		for c := 0; c < comps; c++ {
			off := p.MCTOffsets[c]
			if off == 0 {
				continue
			}
			for i := 0; i < n; i++ {
				e.data[c][i] -= off
			}
		}
	}
	if p.MCTMatrixElementType == 0 && p.MCTReversible {
		im := make([][]int32, comps)
		for r := 0; r < comps; r++ {
			im[r] = make([]int32, comps)
			for k := 0; k < comps; k++ {
				im[r][k] = int32(p.MCTMatrix[r][k])
			}
		}
		for i := 0; i < n; i++ {
			for r := 0; r < comps; r++ {
				var sum int64
				for k := 0; k < comps; k++ {
					sum += int64(im[r][k]) * int64(e.data[k][i])
				}
				out[r][i] = int32(sum)
			}
		}
	} else {
		fixed := make([][]int32, comps)
		for r := 0; r < comps; r++ {
			fixed[r] = make([]int32, comps)
			for k := 0; k < comps; k++ {
				fixed[r][k] = int32(p.MCTMatrix[r][k] * float64(1<<13))
			}
		}
		for i := 0; i < n; i++ {
			for r := 0; r < comps; r++ {
				var sum int32
				for k := 0; k < comps; k++ {
					sum += mctFixedMul(fixed[r][k], e.data[k][i])
				}
				out[r][i] = sum
			}
		}
	}
	e.data = out
}

func (e *Encoder) applyMCTBindings() {
	p := e.params
	if len(p.MCTBindings) == 0 {
		return
	}
	order := e.determineMCTBindingOrder(p.MCTBindings, p.MCORecordOrder, p.Components)
	n := p.Width * p.Height
	for _, idx := range order {
		e.applyMCTBinding(p.MCTBindings[idx], n, p.Components)
	}
}

func (e *Encoder) determineMCTBindingOrder(bindings []j2kparams.MCTBindingParams, mcoOrder []byte, components int) []int {
	order := make([]int, len(bindings))
	for i := range bindings {
		order[i] = i
	}
	if len(mcoOrder) > 0 {
		allowed := j2kstream.MCCIndicesForBindings(bindings, components)
		if j2kstream.ValidMCOOrder(mcoOrder, allowed) {
			if mapped := j2kstream.BindingOrderForMCO(bindings, components, mcoOrder); len(mapped) == len(bindings) {
				order = mapped
			}
		}
	}
	return order
}

func (e *Encoder) applyMCTBinding(b j2kparams.MCTBindingParams, n, components int) {
	compIdx := e.prepareComponentIndices(b.ComponentIDs, components)
	if len(compIdx) == 0 {
		return
	}
	e.applyMCTOffsets(b.Offsets, compIdx, n)
	matrix := e.prepareTransformMatrix(b.Matrix, len(compIdx))
	if b.ElementType == 0 {
		e.applyIntegerMatrixTransform(matrix, compIdx, n)
	} else {
		e.applyFixedPointMatrixTransform(matrix, compIdx, n)
	}
}

func (e *Encoder) prepareComponentIndices(componentIDs []uint16, components int) []int {
	compIDs := componentIDs
	if len(compIDs) == 0 && components > 0 {
		compIDs = make([]uint16, components)
		for i := range compIDs {
			compIDs[i] = uint16(i)
		}
	}
	if len(compIDs) == 0 {
		return nil
	}
	compIdx := make([]int, len(compIDs))
	for i := range compIDs {
		compIdx[i] = int(compIDs[i])
	}
	return compIdx
}

func (e *Encoder) applyMCTOffsets(offsets []int32, compIdx []int, n int) {
	if offsets == nil || len(offsets) != len(compIdx) {
		return
	}
	for idx, cid := range compIdx {
		off := offsets[idx]
		if off == 0 {
			continue
		}
		for i := 0; i < n; i++ {
			e.data[cid][i] -= off
		}
	}
}

func (e *Encoder) prepareTransformMatrix(matrix [][]float64, size int) [][]float64 {
	if matrix != nil && len(matrix) == size {
		return matrix
	}
	result := make([][]float64, size)
	for r := range result {
		result[r] = make([]float64, size)
		if r < size {
			result[r][r] = 1
		}
	}
	return result
}

func (e *Encoder) applyIntegerMatrixTransform(matrix [][]float64, compIdx []int, n int) {
	im := make([][]int32, len(compIdx))
	for r := range matrix {
		im[r] = make([]int32, len(compIdx))
		for k := range matrix[r] {
			im[r][k] = int32(matrix[r][k])
		}
	}
	for i := 0; i < n; i++ {
		out := make([]int32, len(compIdx))
		for r := range im {
			var sum int64
			for k := range im[r] {
				sum += int64(im[r][k]) * int64(e.data[compIdx[k]][i])
			}
			out[r] = int32(sum)
		}
		for r := range out {
			e.data[compIdx[r]][i] = out[r]
		}
	}
}

func (e *Encoder) applyFixedPointMatrixTransform(matrix [][]float64, compIdx []int, n int) {
	fixed := make([][]int32, len(compIdx))
	for r := range matrix {
		fixed[r] = make([]int32, len(compIdx))
		for k := range matrix[r] {
			fixed[r][k] = int32(matrix[r][k] * float64(1<<13))
		}
	}
	for i := 0; i < n; i++ {
		out := make([]int32, len(compIdx))
		for r := range fixed {
			var sum int32
			for k := range fixed[r] {
				sum += mctFixedMul(fixed[r][k], e.data[compIdx[k]][i])
			}
			out[r] = sum
		}
		for r := range out {
			e.data[compIdx[r]][i] = out[r]
		}
	}
}

func mctFixedMul(a, b int32) int32 {
	temp := int64(a)*int64(b) + 4096
	return int32(temp >> 13)
}

// resolveROI normalizes ROI inputs (legacy ROI or ROIConfig) into internal slices.
func (e *Encoder) resolveROI() error {
	e.roiShifts = nil
	e.RoiRects = nil
	e.roiStyles = nil
	e.roiMasks = nil

	// ROIConfig takes priority when present
	if e.params.ROIConfig != nil && !e.params.ROIConfig.IsEmpty() {
		style, shifts, rectsByComp, err := e.params.ROIConfig.ResolveRectangles(e.params.Width, e.params.Height, e.params.Components)
		if err != nil {
			return err
		}
		e.roiShifts = shifts
		e.RoiRects = rectsByComp
		e.roiMasks = j2kparams.BuildMasksFromConfig(e.params.Width, e.params.Height, e.params.Components, rectsByComp, e.params.ROIConfig)
		if len(shifts) > 0 {
			e.roiStyles = make([]byte, len(shifts))
			for i := range e.roiStyles {
				e.roiStyles[i] = style
			}
		}
		return nil
	}

	// Legacy single-rectangle ROI
	if e.params.ROI != nil {
		if !e.params.ROI.IsValid(e.params.Width, e.params.Height) {
			return fmt.Errorf("invalid ROI parameters: %+v", *e.params.ROI)
		}
		e.roiShifts = make([]int, e.params.Components)
		e.RoiRects = make([][]j2kparams.RoiRect, e.params.Components)
		e.roiStyles = make([]byte, e.params.Components)
		e.roiMasks = make([]*j2kparams.Mask, e.params.Components)
		for c := 0; c < e.params.Components; c++ {
			e.roiShifts[c] = e.params.ROI.Shift
			e.roiStyles[c] = 0
			e.RoiRects[c] = []j2kparams.RoiRect{j2kparams.NewRoiRect(e.params.ROI.X0, e.params.ROI.Y0, e.params.ROI.X0+e.params.ROI.Width, e.params.ROI.Y0+e.params.ROI.Height)}
			e.roiMasks[c] = j2kparams.NewMask(e.params.Width, e.params.Height)
			e.roiMasks[c].SetRect(e.params.ROI.X0, e.params.ROI.Y0, e.params.ROI.X0+e.params.ROI.Width, e.params.ROI.Y0+e.params.ROI.Height)
		}
	}

	return nil
}

// writeCOD writes the COD (Coding Style Default) segment
func (e *Encoder) writeCOD(buf *bytes.Buffer) error {
	return j2kstream.WriteCOD(buf, e.header())
}

// getPrecinctSize returns the actual precinct dimensions (in pixels) for a given resolution level
func (e *Encoder) getPrecinctSize(resolutionLevel int) (width, height int) {
	ppx, ppy := e.getPrecinctSizeExponents(resolutionLevel)
	return 1 << ppx, 1 << ppy
}

// calculatePrecinctIndex calculates the precinct index for a code-block
// based on its position within the resolution level
// In JPEG 2000, precincts are defined at the resolution level, and all subbands
// at the same resolution share the same precinct partitioning
// cbX0, cbY0 are in the **resolution reference grid** (not global wavelet space)
func (e *Encoder) calculatePrecinctIndex(cbX0, cbY0, resolutionLevel int) int {
	// Get precinct dimensions for this resolution
	precinctWidth, precinctHeight := e.getPrecinctSize(resolutionLevel)

	// Get resolution dimensions
	resWidth, _ := e.getResolutionDimensions(resolutionLevel)

	// Calculate precinct grid position
	px := cbX0 / precinctWidth
	py := cbY0 / precinctHeight

	// Calculate number of precincts in X direction based on resolution dimensions
	numPrecinctX := (resWidth + precinctWidth - 1) / precinctWidth

	// Linear precinct index
	return py*numPrecinctX + px
}

// toResolutionCoordinates converts global wavelet coordinates to resolution reference grid coordinates
// For resolution 0 (LL subband), the coordinates are already in the correct space
// For resolution > 0, we need to map based on the subband type:
//
//	HL (band=1): coordinates are at offset (subbandWidth, 0)
//	LH (band=2): coordinates are at offset (0, subbandHeight)
//	HH (band=3): coordinates are at offset (subbandWidth, subbandHeight)
func (e *Encoder) toResolutionCoordinates(globalX, globalY, resolutionLevel, band int) (int, int) {
	if resolutionLevel == 0 {
		// LL subband - coordinates are already correct
		return globalX, globalY
	}

	// For resolution > 0, get subband dimensions
	subbandWidth, subbandHeight := e.getSubbandDimensions(resolutionLevel)

	// Map coordinates based on subband type
	// In the wavelet transform, subbands are laid out as:
	// +----+----+
	// | LL | HL |
	// +----+----+
	// | LH | HH |
	// +----+----+
	// So we need to subtract the subband offset to get resolution-local coordinates
	resX := globalX
	resY := globalY

	switch band {
	case 0: // LL (shouldn't happen for res > 0)
		// Already correct
	case 1: // HL (high-low) - right of LL
		resX = globalX - subbandWidth
	case 2: // LH (low-high) - below LL
		resY = globalY - subbandHeight
	case 3: // HH (high-high) - diagonal from LL
		resX = globalX - subbandWidth
		resY = globalY - subbandHeight
	}

	return resX, resY
}

// getSubbandDimensions returns the dimensions of a subband at a resolution level
func (e *Encoder) getSubbandDimensions(resolutionLevel int) (width, height int) {
	// For resolution level r:
	// - r=0: LL subband dimensions = image / (2^numLevels)
	// - r>0: HL/LH/HH subband dimensions = image / (2^(numLevels - r + 1))
	//
	// Simplified: All subbands at any resolution have the same calculation
	// subbandWidth = imageWidth >> (numLevels - resolutionLevel + 1) for res > 0
	// subbandWidth = imageWidth >> numLevels for res == 0

	if resolutionLevel == 0 {
		// LL subband
		width = ceilDivPow2(e.params.Width, e.params.NumLevels)
		height = ceilDivPow2(e.params.Height, e.params.NumLevels)
	} else {
		// HL/LH/HH subbands
		// These come from decomposition level (numLevels - resolutionLevel + 1)
		level := e.params.NumLevels - resolutionLevel + 1
		if level < 0 {
			level = 0
		}
		width = ceilDivPow2(e.params.Width, level)
		height = ceilDivPow2(e.params.Height, level)
	}

	// Ensure minimum size of 1
	if width < 1 {
		width = 1
	}
	if height < 1 {
		height = 1
	}

	return width, height
}

// getResolutionDimensions returns the dimensions of a resolution level
func (e *Encoder) getResolutionDimensions(resolutionLevel int) (width, height int) {
	// For resolution level r:
	// - r=0: LL subband (lowest resolution) = image / (2^numLevels)
	// - r=1: includes HL/LH/HH at decomposition level (numLevels-1) = image / (2^(numLevels-1))
	// - r=numLevels: highest resolution = full image
	//
	// Formula: width = imageWidth / (2^(numLevels - resolutionLevel))

	divisor := e.params.NumLevels - resolutionLevel
	if divisor < 0 {
		divisor = 0
	}

	width = ceilDivPow2(e.params.Width, divisor)
	height = ceilDivPow2(e.params.Height, divisor)

	// Ensure minimum size of 1
	if width < 1 {
		width = 1
	}
	if height < 1 {
		height = 1
	}

	return width, height
}

// ceilDivPow2 computes ceil(n / 2^pow) for pow >= 0.
func ceilDivPow2(n, pow int) int {
	if pow <= 0 {
		return n
	}
	divisor := 1 << pow
	return (n + divisor - 1) / divisor
}

// getPrecinctSizeExponents returns the precinct size exponents (PPx, PPy) for a given resolution level
// PPx and PPy are stored as log2 values (e.g., PPx=7 means width=2^7=128)
// ISO/IEC 15444-1 specifies that precinct sizes should be adjusted per resolution level
func (e *Encoder) getPrecinctSizeExponents(resolutionLevel int) (ppx, ppy uint8) {
	return j2kstream.PrecinctSizeExponents(e.params, resolutionLevel)
}

func (e *Encoder) quantizationInfo() j2kstream.QuantizationInfo {
	if e.qcdReady {
		return j2kstream.QuantizationInfo{
			Style:     e.qcdStyle,
			GuardBits: e.qcdGuard,
			Expn:      e.qcdExpn,
			Steps:     e.qcdSteps,
		}
	}

	p := e.params
	info := j2kstream.QuantizationInfo{}

	if p.Lossless {
		info.Style = 0
		info.GuardBits = 2
		expn := make([]int, 0, 3*p.NumLevels+1)
		for res := 0; res <= p.NumLevels; res++ {
			if res == 0 {
				expn = append(expn, p.BitDepth+losslessLog2Gain(res, 0))
			} else {
				expn = append(expn, p.BitDepth+losslessLog2Gain(res, 1))
				expn = append(expn, p.BitDepth+losslessLog2Gain(res, 2))
				expn = append(expn, p.BitDepth+losslessLog2Gain(res, 3))
			}
		}
		info.Expn = expn
	} else {
		info.Style = 2
		quantParams := e.lossyQuantizationParams()
		steps := quantParams.EncodedSteps
		expn := make([]int, len(steps))
		for i, step := range steps {
			expn[i] = int((step >> 11) & 0x1F)
		}
		info.GuardBits = quantParams.GuardBits
		info.Expn = expn
		info.Steps = steps
	}

	e.qcdReady = true
	e.qcdStyle = info.Style
	e.qcdGuard = info.GuardBits
	e.qcdExpn = info.Expn
	e.qcdSteps = info.Steps

	return info
}

func (e *Encoder) lossyQuantizationParams() *quant.QuantizationParams {
	if len(e.params.CustomQuantSteps) > 0 {
		steps := encodeQuantStepsFromFloats(e.params.CustomQuantSteps, e.params.BitDepth)
		return &quant.QuantizationParams{
			Style:        2,
			GuardBits:    2,
			StepSizes:    append([]float64(nil), e.params.CustomQuantSteps...),
			EncodedSteps: steps,
		}
	}
	if len(e.params.LayerRates) > 0 {
		return quant.CalculateDefaultQuantizationParams(e.params.NumLevels, e.params.BitDepth)
	}
	return quant.CalculateQuantizationParams(e.params.Quality, e.params.NumLevels, e.params.BitDepth)
}

func losslessLog2Gain(res, band int) int {
	if res == 0 {
		return 0
	}
	if band == 3 {
		return 2
	}
	return 1
}

func (e *Encoder) bandNumbps(res, band int) int {
	return j2kstream.BandNumbps(e.quantizationInfo(), e.params.NumLevels, res, band, classicPlan.SubbandIndex)
}

// writeQCD writes the QCD (Quantization Default) segment
func (e *Encoder) writeQCD(buf *bytes.Buffer) error {
	return j2kstream.WriteQCD(buf, e.header())
}

// DefaultComment returns the COM marker text written when EncodeParams.Comment
// is empty.
func DefaultComment() string { return version.Comment() }

// writeVersionCOM writes a COM (Comment) marker with version information.
// This matches the reference's behavior of including a version string.
func (e *Encoder) writeVersionCOM(buf *bytes.Buffer) error {
	return j2kstream.WriteVersionCOM(buf, e.header())
}

// writeTileRGN writes ROI marker segments in tile-part header.
// This allows tile-specific ROI information (optional enhancement).
func (e *Encoder) writeTileRGN(buf *bytes.Buffer) error {
	return j2kstream.WriteRGN(buf, e.header())
}

// writeTiles writes all tile data
func (e *Encoder) writeTiles(buf *bytes.Buffer) error {
	_, _, _, e.numTiles = j2kstream.TileGrid(e.params)
	return j2kstream.WriteTiles(buf, e.tilePlan())
}

// writeTilesWithGlobalRateDistortion performs global PCRD allocation across tiles.

// writeTile writes a single tile
func (e *Encoder) writeTile(buf *bytes.Buffer, tileIdx, x0, y0, width, height int) error {
	transformedData := e.transformTile(x0, y0, width, height)
	// Encode tile data
	tileBytes := e.encodeTileData(transformedData, width, height)
	e.releaseQuantizedData(transformedData)

	// Build tile-part header (e.g., RGN) to compute Psot correctly
	tileHeader := &bytes.Buffer{}
	if err := e.writeTileRGN(tileHeader); err != nil {
		return fmt.Errorf("failed to write tile-part RGN: %w", err)
	}

	return codestream.WriteTilePart(buf, codestream.TilePart{
		TileIndex: tileIdx,
		PartIndex: 0,
		PartCount: 1,
		Header:    tileHeader.Bytes(),
		Data:      tileBytes,
	})
}

// applyWaveletTransform applies wavelet transform to tile data
func (e *Encoder) applyWaveletTransform(tileData [][]int32, width, height, x0, y0 int) [][]int32 {
	if e.params.NumLevels == 0 {
		// No transform
		return tileData
	}

	if e.params.Lossless {
		// Apply 5/3 reversible wavelet transform (lossless) in place: tileData is
		// already a private copy of the tile, so a second copy is wasted work.
		for c := 0; c < len(tileData); c++ {
			wavelet.ForwardMultilevelWithParity(tileData[c], width, height, e.params.NumLevels, x0, y0)
		}
		return tileData
	}
	floatData := make([][]float32, len(tileData))
	for c := range tileData {
		floatData[c] = wavelet.ConvertInt32ToFloat32(tileData[c])
	}
	return e.applyIrreversibleWaveletTransform(floatData, width, height, x0, y0)
}

func (e *Encoder) transformTile(x0, y0, width, height int) [][]int32 {
	if e.irreversibleMCTData != nil {
		tileData := make([][]float32, e.params.Components)
		for c := range tileData {
			tileData[c] = make([]float32, width*height)
			for ty := 0; ty < height; ty++ {
				srcIdx := (y0+ty)*e.params.Width + x0
				dstIdx := ty * width
				copy(tileData[c][dstIdx:dstIdx+width], e.irreversibleMCTData[c][srcIdx:srcIdx+width])
			}
		}
		return e.applyIrreversibleWaveletTransform(tileData, width, height, x0, y0)
	}

	tileData := make([][]int32, e.params.Components)
	for c := range tileData {
		tileData[c] = make([]int32, width*height)
		for ty := 0; ty < height; ty++ {
			srcIdx := (y0+ty)*e.params.Width + x0
			dstIdx := ty * width
			copy(tileData[c][dstIdx:dstIdx+width], e.data[c][srcIdx:srcIdx+width])
		}
	}
	return e.applyWaveletTransform(tileData, width, height, x0, y0)
}

func (e *Encoder) applyIrreversibleWaveletTransform(tileData [][]float32, width, height, x0, y0 int) [][]int32 {
	if e.params.NumLevels == 0 {
		transformed := make([][]int32, len(tileData))
		for c := range tileData {
			transformed[c] = wavelet.ConvertFloat32ToInt32(tileData[c], 0)
		}
		return transformed
	}

	transformed := make([][]int32, len(tileData))
	quantParams := e.lossyQuantizationParams()
	stepSizes := quant.RuntimeQuantizationSteps(quantParams.EncodedSteps, e.params.NumLevels, e.params.BitDepth)
	subbands := e.quantizationSubbands(width, height, x0, y0)
	for c := 0; c < len(tileData); c++ {
		// reference stores irreversible tile samples as FLOAT32 through DWT and T1 input.
		// Apply forward multilevel 9/7 DWT
		wavelet.ForwardMultilevel97Float32WithParity(tileData[c], width, height, e.params.NumLevels, x0, y0, wavelet.Reference97)
		// Apply quantization per subband using float coefficients
		transformed[c] = quant.QuantizeFloatSubbands(tileData[c], width, subbands, stepSizes)
	}
	e.quantizedPooled = true
	return transformed
}

// quantizationSubbands lists the subband rectangles in the order the runtime
// step sizes are indexed (LL, HL1, LH1, HH1, HL2, ...).
func (e *Encoder) quantizationSubbands(width, height, x0, y0 int) []quant.Subband {
	numLevels := e.params.NumLevels
	subbands := make([]quant.Subband, 0, 3*numLevels+1)
	for res := 0; res <= numLevels; res++ {
		for _, b := range bandInfosForResolution(width, height, x0, y0, numLevels, res) {
			subbands = append(subbands, quant.Subband{
				Index:   len(subbands),
				Band:    b.band,
				OffsetX: b.offsetX,
				OffsetY: b.offsetY,
				Width:   b.width,
				Height:  b.height,
			})
		}
	}
	return subbands
}

type bandInfo struct {
	band             int
	width, height    int
	offsetX, offsetY int
}

func splitLengths(n int, even bool) (low int) {
	if even {
		return (n + 1) / 2
	}
	return n / 2
}

func isEven(value int) bool {
	return value&1 == 0
}

func nextCoord(value int) int {
	return (value + 1) >> 1
}

func resolutionDimsWithOrigin(width, height, x0, y0, numLevels, res int) (resW, resH int) {
	levelNo := numLevels - res
	if levelNo < 0 {
		levelNo = 0
	}
	resW = width
	resH = height
	resX0 := x0
	resY0 := y0
	for i := 0; i < levelNo; i++ {
		lowW := splitLengths(resW, isEven(resX0))
		lowH := splitLengths(resH, isEven(resY0))
		resW = lowW
		resH = lowH
		resX0 = nextCoord(resX0)
		resY0 = nextCoord(resY0)
	}
	return
}

func bandInfosForResolution(width, height, x0, y0, numLevels, res int) []bandInfo {
	resW, resH := resolutionDimsWithOrigin(width, height, x0, y0, numLevels, res)
	if res == 0 {
		return []bandInfo{{
			band:   0,
			width:  resW,
			height: resH,
		}}
	}
	lowW, lowH := resolutionDimsWithOrigin(width, height, x0, y0, numLevels, res-1)
	highW := resW - lowW
	highH := resH - lowH
	return []bandInfo{
		{band: 1, width: highW, height: lowH, offsetX: lowW, offsetY: 0},
		{band: 2, width: lowW, height: highH, offsetX: 0, offsetY: lowH},
		{band: 3, width: highW, height: highH, offsetX: lowW, offsetY: lowH},
	}
}

func (e *Encoder) buildTilePacketEncoder(tileData [][]int32, width, height int) (*t2.PacketEncoder, []*t2.PrecinctCodeBlock) {
	packetEnc := t2.NewPacketEncoder(
		e.params.Components,
		e.params.NumLayers,
		e.params.NumLevels+1,                           // numResolutions = numLevels + 1
		t2.ProgressionOrder(e.params.ProgressionOrder), // Cast uint8 to ProgressionOrder
	)
	packetEnc.SetImageDimensions(width, height)
	precinctWidths := make([]int, e.params.NumLevels+1)
	precinctHeights := make([]int, e.params.NumLevels+1)
	for res := 0; res <= e.params.NumLevels; res++ {
		pw, ph := e.getPrecinctSize(res)
		precinctWidths[res] = pw
		precinctHeights[res] = ph
	}
	packetEnc.SetPrecinctSizes(precinctWidths, precinctHeights)
	for comp := 0; comp < e.params.Components; comp++ {
		packetEnc.SetComponentSampling(comp, 1, 1)
		packetEnc.SetComponentBounds(comp, 0, 0, width, height)
	}
	allBlocks := make([]*t2.PrecinctCodeBlock, 0)

	// Process each component
	for comp := 0; comp < e.params.Components; comp++ {
		// Global code-block index across all resolutions
		globalCBIdx := 0

		// Process each resolution level
		// Resolution 0 = LL subband (lowest frequency)
		// Resolution 1+ = HL, LH, HH subbands
		for res := 0; res <= e.params.NumLevels; res++ {
			// Get subband dimensions for this resolution
			subbands := e.getSubbandsForResolution(tileData[comp], width, height, res)

			// Process each subband
			for _, subband := range subbands {
				// Partition subband into code-blocks
				codeBlocks := e.partitionIntoCodeBlocks(subband, comp)

				// Encode each code-block with T1
				for _, cb := range codeBlocks {
					encodedCB := e.encodeCodeBlock(cb, globalCBIdx)

					// Set the code-block index correctly
					encodedCB.Index = globalCBIdx
					// Calculate precinct index based on code-block position
					// Convert from global wavelet space to resolution reference grid
					resX0, resY0 := e.toResolutionCoordinates(encodedCB.X0, encodedCB.Y0, res, subband.band)
					precinctIdx := e.calculatePrecinctIndex(resX0, resY0, res)
					precinctWidth, precinctHeight := e.getPrecinctSize(res)
					px := resX0 / precinctWidth
					py := resY0 / precinctHeight
					localX := resX0 - px*precinctWidth
					localY := resY0 - py*precinctHeight
					encodedCB.CBX = localX / e.params.CodeBlockWidth
					encodedCB.CBY = localY / e.params.CodeBlockHeight

					// Add to T2 packet encoder
					packetEnc.AddCodeBlock(comp, res, precinctIdx, encodedCB)
					allBlocks = append(allBlocks, encodedCB)
					globalCBIdx++
				}
			}
		}
	}

	return packetEnc, allBlocks
}

// encodeTileData encodes tile data using T1 and T2 encoding.
func (e *Encoder) encodeTileData(tileData [][]int32, width, height int) []byte {
	return e.packetsToBytes(e.encodeTilePackets(tileData, width, height))
}

func (e *Encoder) encodeTilePackets(tileData [][]int32, width, height int) []t2.Packet {
	packetEnc, allBlocks := e.buildTilePacketEncoder(tileData, width, height)

	// Apply rate-distortion optimized allocation (PCRD) if layered or TargetRatio is requested.
	if e.rateControlled() {
		origBytes := e.params.Width * e.params.Height * e.params.Components * ((e.params.BitDepth + 7) / 8)
		e.applyRateDistortionGlobal(allBlocks, []*t2.PacketEncoder{packetEnc}, origBytes, 1)
	}

	// Generate packets
	packetEnc.ResetState()
	packets, err := packetEnc.EncodePackets()
	if err != nil {
		// Fallback to empty packet on error
		return []t2.Packet{{ResolutionLevel: 0, Header: []byte{0x00}}}
	}

	return packets
}

func (e *Encoder) packetsToBytes(packets []t2.Packet) []byte {
	// reference applies bit-stuffing only to packet headers (handled during header encoding).
	buf := &bytes.Buffer{}
	for _, packet := range packets {
		// Header already contains reference-style bit stuffing.
		buf.Write(packet.Header)
		// Body is raw code-block data (no byte stuffing).
		buf.Write(packet.Body)
	}
	return buf.Bytes()
}

// estimateFixedOverhead builds main header segments to estimate constant bytes (excluding tile packet data).

func (e *Encoder) estimateFixedOverheadForTiles(numTiles int) int {
	return e.header().EstimateFixedOverheadForTiles(numTiles)
}

// rateControlled reports whether the codestream has to be truncated to a byte
// budget. A rate ladder requests that even with a single layer, which is how a
// rate-only profile expresses one layer at a fixed compression ratio; a
// lossless encode keeps every pass and never truncates.
func (e *Encoder) rateControlled() bool {
	if e.params.NumLayers > 1 || e.params.TargetRatio > 0 {
		return true
	}
	return !e.params.Lossless && len(e.params.LayerRates) > 0
}

func (e *Encoder) applyRateDistortionGlobal(blocks []*t2.PrecinctCodeBlock, packetEncs []*t2.PacketEncoder, origBytes int, numTiles int) {
	if len(blocks) == 0 {
		return
	}
	if e.params.NumLayers <= 0 {
		e.params.NumLayers = 1
	}

	if len(e.params.LayerRates) > 0 {
		// The threshold search measures the encoded packets like the reference's
		// t2_encode_packets(THRESH_CALC), so a layer cannot overshoot its
		// byte target by the packet headers.
		e.applyRateDistortionWithBudget(blocks, packetEncs, 0)
		return
	}

	if e.params.UsePCRDOpt && e.params.TargetRatio > 0 {
		targetTotal := float64(origBytes) / e.params.TargetRatio
		fixed := float64(e.estimateFixedOverheadForTiles(numTiles))
		if targetTotal <= fixed {
			e.applyRateDistortion(blocks, origBytes)
			return
		}
		// One analytic allocation, then at most one measured correction. The
		// old loop re-encoded every packet up to twelve times to converge on the
		// same budget.
		targetData := targetTotal - fixed
		budget := targetData
		e.applyRateDistortionWithBudget(blocks, packetEncs, budget)
		if pktBytes, err := sumPacketBytes(packetEncs); err == nil && pktBytes > 0 {
			if math.Abs(float64(pktBytes)-targetData)/targetData > 0.05 {
				scale := targetData / float64(pktBytes)
				if scale < 0.5 {
					scale = 0.5
				}
				if scale > 1.5 {
					scale = 1.5
				}
				e.applyRateDistortionWithBudget(blocks, packetEncs, budget*scale)
			}
		}
		return
	}

	e.applyRateDistortion(blocks, origBytes)
}

// sumPacketBytes measures the packet payloads of every tile without keeping them.
func sumPacketBytes(packetEncs []*t2.PacketEncoder) (int, error) {
	total := 0
	for _, pe := range packetEncs {
		if pe == nil {
			continue
		}
		pe.ResetState()
		packets, err := pe.EncodePackets()
		if err != nil {
			return 0, err
		}
		for _, p := range packets {
			total += len(p.Header) + len(p.Body)
		}
	}
	return total, nil
}

// applyRateDistortionWithBudget performs allocation using a target total packet-data budget in bytes.
func (e *Encoder) applyRateDistortionWithBudget(blocks []*t2.PrecinctCodeBlock, packetEncs []*t2.PacketEncoder, targetBudget float64) {
	numLayers, appendLossless := e.initRDLayerConfig()
	passesPerBlock, totalRate := e.collectRDPassesAndRate(blocks)
	budget := e.computeRDBudget(targetBudget, totalRate)
	var measurer rd.PacketRateMeasurer
	if len(packetEncs) > 0 {
		measurer = func(layer int, selected []int, committed [][]int) (int, error) {
			return rd.MeasureLayerSelectionBytes(packetEncs, blocks, numLayers, layer, selected, committed)
		}
	}
	alloc := e.computeRDLayerAllocation(passesPerBlock, measurer, numLayers, budget)
	for idx, cb := range blocks {
		e.finalizeRDCodeBlockLayers(cb, idx, numLayers, alloc, appendLossless)
	}
}

func (e *Encoder) initRDLayerConfig() (int, bool) {
	numLayers := e.params.NumLayers
	if numLayers <= 0 {
		numLayers = 1
	}
	appendLossless := e.params.AppendLosslessLayer && numLayers > 1
	if e.params.Lossless && numLayers > 1 {
		appendLossless = true
	}
	return numLayers, appendLossless
}

func (e *Encoder) collectRDPassesAndRate(blocks []*t2.PrecinctCodeBlock) ([][]t1.PassData, float64) {
	passesPerBlock := make([][]t1.PassData, 0, len(blocks))
	totalRate := 0.0
	for _, cb := range blocks {
		passesPerBlock = append(passesPerBlock, cb.Passes)
		if len(cb.Passes) > 0 {
			last := cb.Passes[len(cb.Passes)-1]
			bytes := last.Rate
			if bytes == 0 {
				bytes = last.ActualBytes
			}
			totalRate += float64(bytes)
		}
	}
	return passesPerBlock, totalRate
}

func (e *Encoder) computeRDBudget(targetBudget, totalRate float64) float64 {
	budget := targetBudget
	if budget <= 0 || budget > totalRate {
		budget = totalRate
	}
	return budget
}

func (e *Encoder) computeRDLayerAllocation(passesPerBlock [][]t1.PassData, measurer rd.PacketRateMeasurer, numLayers int, budget float64) *rd.LayerAllocation {
	if len(e.params.LayerRates) > 0 {
		layerBudgets := e.layerBudgets(budget)
		return rd.AllocateLayersThresholdMeasured(passesPerBlock, layerBudgets, measurer)
	}
	if e.params.UsePCRDOpt && e.params.TargetRatio > 8.0 {
		layerBudgets := rd.ComputeLayerBudgets(budget, numLayers, e.params.LayerBudgetStrategy)
		return rd.AllocateLayersWithLambda(passesPerBlock, numLayers, layerBudgets, e.params.LambdaTolerance)
	}
	return rd.AllocateLayersRateDistortionPasses(passesPerBlock, numLayers, budget)
}

func (e *Encoder) layerBudgets(fullBudget float64) []float64 {
	numLayers := e.params.NumLayers
	if numLayers <= 0 {
		numLayers = 1
	}
	budgets := make([]float64, numLayers)
	sizePixel := float64(e.params.Components * e.params.BitDepth)
	bitsEmpty := 8.0
	pixels := float64(e.params.Width * e.params.Height)
	if e.params.Components <= 0 || e.params.BitDepth <= 0 || pixels <= 0 {
		for i := range budgets {
			budgets[i] = fullBudget
		}
		return budgets
	}
	for i := range budgets {
		rate := 0.0
		if i < len(e.params.LayerRates) {
			rate = e.params.LayerRates[i]
		}
		if rate <= 0 {
			// A zero rate explicitly requests the reference all-pass layer.
			budgets[i] = 0
			continue
		}
		budget := (sizePixel * pixels) / (rate * bitsEmpty)
		if e.mainHeaderBytes > 0 {
			numTiles := e.numTiles
			if numTiles <= 0 {
				numTiles = 1
			}
			budget -= float64(e.mainHeaderBytes) / float64(numTiles)
		}
		if budget < 30 {
			budget = 30
		}
		budget = math.Ceil(budget)
		if budget > fullBudget {
			budget = fullBudget
		}
		budgets[i] = budget
	}
	return budgets
}

func (e *Encoder) finalizeRDCodeBlockLayers(cb *t2.PrecinctCodeBlock, idx, numLayers int, alloc *rd.LayerAllocation, appendLossless bool) {
	if len(cb.Passes) == 0 || cb.CompleteData == nil {
		return
	}
	e.initRDPassLengths(cb)
	cb.LayerPasses = make([]int, numLayers)
	cb.LayerData = make([][]byte, numLayers)
	e.allocateRDLayerData(cb, idx, numLayers, alloc)
	if appendLossless && len(cb.Passes) > 0 {
		e.appendRDLosslessLayer(cb, numLayers)
	}
	cb.Data = cb.CompleteData
	cb.UseTERMALL = e.classicCodeBlockStyle()&0x04 != 0
}

func (e *Encoder) initRDPassLengths(cb *t2.PrecinctCodeBlock) {
	if len(cb.PassLengths) == 0 {
		cb.PassLengths = make([]int, len(cb.Passes))
		for i, p := range cb.Passes {
			cb.PassLengths[i] = p.Rate
		}
	}
}

func (e *Encoder) allocateRDLayerData(cb *t2.PrecinctCodeBlock, idx, numLayers int, alloc *rd.LayerAllocation) {
	prevEnd := 0
	for layer := 0; layer < numLayers; layer++ {
		passCount := alloc.GetPassesForLayer(idx, layer)
		if passCount > len(cb.Passes) {
			passCount = len(cb.Passes)
		}
		cb.LayerPasses[layer] = passCount
		end := prevEnd
		if passCount > 0 {
			end = cb.Passes[passCount-1].Rate
			if end == 0 {
				end = cb.Passes[passCount-1].ActualBytes
			}
		}
		if end < prevEnd {
			end = prevEnd
		}
		if end > len(cb.CompleteData) {
			end = len(cb.CompleteData)
		}
		cb.LayerData[layer] = cb.CompleteData[prevEnd:end]
		prevEnd = end
	}
}

func (e *Encoder) appendRDLosslessLayer(cb *t2.PrecinctCodeBlock, numLayers int) {
	last := numLayers - 1
	prevPasses := 0
	if last > 0 && (last-1) < len(cb.LayerPasses) {
		prevPasses = cb.LayerPasses[last-1]
	}
	if prevPasses < 0 {
		prevPasses = 0
	}
	if prevPasses > len(cb.Passes) {
		prevPasses = len(cb.Passes)
	}
	fullPasses := len(cb.Passes)
	cb.LayerPasses[last] = fullPasses
	start := 0
	if prevPasses > 0 {
		start = cb.Passes[prevPasses-1].Rate
		if start == 0 {
			start = cb.Passes[prevPasses-1].ActualBytes
		}
	}
	end := cb.Passes[fullPasses-1].Rate
	if end == 0 {
		end = cb.Passes[fullPasses-1].ActualBytes
	}
	if start < 0 {
		start = 0
	}
	if end < start {
		end = start
	}
	if end > len(cb.CompleteData) {
		end = len(cb.CompleteData)
	}
	cb.LayerData[last] = cb.CompleteData[start:end]
}

// applyRateDistortion truncates/allocates passes across layers using PCRD-style allocation.
func (e *Encoder) applyRateDistortion(blocks []*t2.PrecinctCodeBlock, origBytes int) {
	numLayers := e.params.NumLayers
	if numLayers <= 0 {
		numLayers = 1
	}
	appendLossless := e.params.AppendLosslessLayer && numLayers > 1
	if e.params.Lossless && numLayers > 1 {
		appendLossless = true
	}
	if len(blocks) == 0 {
		return
	}
	passesPerBlock, totalRate := e.collectPassesAndRate(blocks)
	budget, alloc := e.computeBudgetAndAlloc(passesPerBlock, numLayers, totalRate, origBytes)
	if budget > 0 && budget < totalRate {
		e.enforceGlobalBudget(alloc, passesPerBlock, numLayers, totalRate, budget)
	}
	for idx, cb := range blocks {
		e.finalizeBlock(cb, numLayers, alloc, idx, appendLossless)
	}
}

func passBytes(passes []t1.PassData, count int) int {
	if count <= 0 {
		return 0
	}
	if count > len(passes) {
		count = len(passes)
	}
	b := passes[count-1].Rate
	if b == 0 {
		b = passes[count-1].ActualBytes
	}
	return b
}

func (e *Encoder) collectPassesAndRate(blocks []*t2.PrecinctCodeBlock) ([][]t1.PassData, float64) {
	passesPerBlock := make([][]t1.PassData, 0, len(blocks))
	totalRate := 0.0
	for _, cb := range blocks {
		passesPerBlock = append(passesPerBlock, cb.Passes)
		if len(cb.Passes) > 0 {
			last := cb.Passes[len(cb.Passes)-1]
			bytes := last.Rate
			if bytes == 0 {
				bytes = last.ActualBytes
			}
			totalRate += float64(bytes)
		}
	}
	return passesPerBlock, totalRate
}

func (e *Encoder) computeBudgetAndAlloc(passesPerBlock [][]t1.PassData, numLayers int, totalRate float64, origBytes int) (float64, *rd.LayerAllocation) {
	budget := totalRate
	if e.params.TargetRatio > 0 && origBytes > 0 {
		effectiveTargetRatio := e.params.TargetRatio
		if !e.params.UsePCRDOpt && effectiveTargetRatio > 6.0 {
			effectiveTargetRatio = 6.0
		}
		target := float64(origBytes) / effectiveTargetRatio
		if target < budget {
			budget = target
		}
	}
	var alloc *rd.LayerAllocation
	if e.params.UsePCRDOpt {
		layerBudgets := rd.ComputeLayerBudgets(budget, numLayers, e.params.LayerBudgetStrategy)
		alloc = rd.AllocateLayersWithLambda(passesPerBlock, numLayers, layerBudgets, e.params.LambdaTolerance)
	} else {
		alloc = rd.AllocateLayersRateDistortionPasses(passesPerBlock, numLayers, budget)
	}
	return budget, alloc
}

func (e *Encoder) enforceGlobalBudget(alloc *rd.LayerAllocation, passesPerBlock [][]t1.PassData, numLayers int, totalRate, budget float64) {
	for idx, passes := range passesPerBlock {
		fullBytes := passBytes(passes, len(passes))
		if fullBytes == 0 {
			continue
		}
		allowed := int(math.Floor(budget * float64(fullBytes) / totalRate))
		if allowed <= 0 && len(passes) > 0 {
			allowed = passBytes(passes, 1)
		}
		passCount := 0
		for i := 0; i < len(passes); i++ {
			if passBytes(passes, i+1) <= allowed {
				passCount = i + 1
			} else {
				break
			}
		}
		if passCount == 0 && len(passes) > 0 {
			passCount = 1
		}
		for layer := 0; layer < numLayers; layer++ {
			frac := float64(layer+1) / float64(numLayers)
			layerPass := int(math.Ceil(frac * float64(passCount)))
			if layerPass > passCount {
				layerPass = passCount
			}
			if layer > 0 && layerPass < alloc.CodeBlockPasses[idx][layer-1] {
				layerPass = alloc.CodeBlockPasses[idx][layer-1]
			}
			alloc.CodeBlockPasses[idx][layer] = layerPass
		}
	}
}

func (e *Encoder) finalizeBlock(cb *t2.PrecinctCodeBlock, numLayers int, alloc *rd.LayerAllocation, idx int, appendLossless bool) {
	if len(cb.Passes) == 0 || cb.CompleteData == nil {
		return
	}
	if len(cb.PassLengths) == 0 {
		cb.PassLengths = make([]int, len(cb.Passes))
		for i, p := range cb.Passes {
			cb.PassLengths[i] = p.Rate
		}
	}
	cb.LayerPasses = make([]int, numLayers)
	cb.LayerData = make([][]byte, numLayers)
	prevEnd := 0
	for layer := 0; layer < numLayers; layer++ {
		passCount := alloc.GetPassesForLayer(idx, layer)
		if passCount > len(cb.Passes) {
			passCount = len(cb.Passes)
		}
		cb.LayerPasses[layer] = passCount
		end := prevEnd
		if passCount > 0 {
			end = cb.Passes[passCount-1].Rate
			if end == 0 {
				end = cb.Passes[passCount-1].ActualBytes
			}
		}
		if end < prevEnd {
			end = prevEnd
		}
		if end > len(cb.CompleteData) {
			end = len(cb.CompleteData)
		}
		cb.LayerData[layer] = cb.CompleteData[prevEnd:end]
		prevEnd = end
	}
	if appendLossless && len(cb.Passes) > 0 {
		last := numLayers - 1
		prevPasses := 0
		if last > 0 && (last-1) < len(cb.LayerPasses) {
			prevPasses = cb.LayerPasses[last-1]
		}
		if prevPasses < 0 {
			prevPasses = 0
		}
		if prevPasses > len(cb.Passes) {
			prevPasses = len(cb.Passes)
		}
		fullPasses := len(cb.Passes)
		cb.LayerPasses[last] = fullPasses
		start := 0
		if prevPasses > 0 {
			start = cb.Passes[prevPasses-1].Rate
			if start == 0 {
				start = cb.Passes[prevPasses-1].ActualBytes
			}
		}
		end := cb.Passes[fullPasses-1].Rate
		if end == 0 {
			end = cb.Passes[fullPasses-1].ActualBytes
		}
		if start < 0 {
			start = 0
		}
		if end < start {
			end = start
		}
		if end > len(cb.CompleteData) {
			end = len(cb.CompleteData)
		}
		cb.LayerData[last] = cb.CompleteData[start:end]
	}
	cb.Data = cb.CompleteData
	cb.UseTERMALL = false
}

// subbandInfo represents a wavelet subband
type subbandInfo struct {
	data   []int32 // Coefficient data (points into the coefficient array)
	stride int     // Row stride of data in the coefficient array
	x0, y0 int     // Subband origin
	width  int     // Subband width
	height int     // Subband height
	band   int     // Band type: 0=LL, 1=HL, 2=LH, 3=HH
	res    int     // Resolution level (0=LL)
	scale  int     // Scale factor to map subband coords to full resolution (power of two)
}

// getSubbandsForResolution extracts subbands for a specific resolution level
// getSubbandsForResolution returns the subband descriptors of one resolution
// level. The descriptors point into the coefficient array with its full row
// stride, so a band is never copied out before it is partitioned.
func (e *Encoder) getSubbandsForResolution(data []int32, width, height, resolution int) []subbandInfo {
	// Resolution 0 contains only the LL subband (approximation).
	// Resolution r > 0 contains the HL, LH and HH subbands of level r.
	if resolution == 0 {
		// Use ceiling division to match the JPEG 2000 standard and reference.
		divisor := 1 << e.params.NumLevels
		llWidth := (width + divisor - 1) / divisor   // Ceiling division
		llHeight := (height + divisor - 1) / divisor // Ceiling division
		return []subbandInfo{{
			data:   data,
			stride: width,
			x0:     0,
			y0:     0,
			width:  llWidth,
			height: llHeight,
			band:   0, // LL
			res:    0,
			scale:  divisor,
		}}
	}

	// reference uses levelDiff = numResolutions - 1 - resno.
	level := e.params.NumLevels - resolution
	if level < 0 {
		level = 0
	}
	// reference band geometry (see tcd.c): bandno 1=HL, 2=LH, 3=HH, with
	// x0b = bandno&1, y0b = bandno>>1 and
	// width = ceildivpow2(image_width-(x0b<<level), level+1).
	ceildivpow2 := func(a, b int) int {
		return (a + (1 << b) - 1) >> b
	}
	scale := 1 << (level + 1)
	llWidth := ceildivpow2(width-(0<<level), level+1)
	llHeight := ceildivpow2(height-(0<<level), level+1)
	return []subbandInfo{
		{
			data:   data,
			stride: width,
			x0:     llWidth,
			y0:     0,
			width:  ceildivpow2(width-(1<<level), level+1),
			height: ceildivpow2(height-(0<<level), level+1),
			band:   1, // HL
			res:    resolution,
			scale:  scale,
		},
		{
			data:   data,
			stride: width,
			x0:     0,
			y0:     llHeight,
			width:  ceildivpow2(width-(0<<level), level+1),
			height: ceildivpow2(height-(1<<level), level+1),
			band:   2, // LH
			res:    resolution,
			scale:  scale,
		},
		{
			data:   data,
			stride: width,
			x0:     llWidth,
			y0:     llHeight,
			width:  ceildivpow2(width-(1<<level), level+1),
			height: ceildivpow2(height-(1<<level), level+1),
			band:   3, // HH
			res:    resolution,
			scale:  scale,
		},
	}
}

type codeBlockInfo struct {
	compIdx  int
	data     []int32
	width    int
	height   int
	globalX0 int // Global X position in coefficient array
	globalY0 int // Global Y position in coefficient array
	cbx      int // Code-block X index within subband
	cby      int // Code-block Y index within subband
	scale    int // Downsampling factor from full resolution (reserved)
	resLevel int // Resolution level (0=LL)
	band     int // Subband identifier (0=LL,1=HL,2=LH,3=HH)
	mask     [][]bool
}

// partitionIntoCodeBlocks partitions a subband into code-blocks
func (e *Encoder) partitionIntoCodeBlocks(subband subbandInfo, compIdx int) []codeBlockInfo {
	cbWidth := e.params.CodeBlockWidth
	cbHeight := e.params.CodeBlockHeight

	numCBX := (subband.width + cbWidth - 1) / cbWidth
	numCBY := (subband.height + cbHeight - 1) / cbHeight

	codeBlocks := make([]codeBlockInfo, 0, numCBX*numCBY)

	for cby := 0; cby < numCBY; cby++ {
		for cbx := 0; cbx < numCBX; cbx++ {
			// Calculate code-block bounds
			x0 := cbx * cbWidth
			y0 := cby * cbHeight
			x1 := x0 + cbWidth
			y1 := y0 + cbHeight

			if x1 > subband.width {
				x1 = subband.width
			}
			if y1 > subband.height {
				y1 = subband.height
			}

			actualWidth := x1 - x0
			actualHeight := y1 - y0

			// Extract code-block data. Each row is contiguous in the subband, so a row
			// copy replaces the per-sample loop.
			cbData := make([]int32, actualWidth*actualHeight)
			for y := 0; y < actualHeight; y++ {
				src := (subband.y0+y0+y)*subband.stride + subband.x0 + x0
				if src >= len(subband.data) {
					break
				}
				n := actualWidth
				if src+n > len(subband.data) {
					n = len(subband.data) - src
				}
				copy(cbData[y*actualWidth:y*actualWidth+n], subband.data[src:src+n])
			}

			// Store code-block with its dimensions and global position
			globalX0 := subband.x0 + x0
			globalY0 := subband.y0 + y0

			var mask [][]bool
			if compIdx < len(e.roiMasks) && e.roiMasks[compIdx] != nil {
				// Use subband.scale to map subband coords to full resolution
				step := max(1, subband.scale)
				fullX0 := (subband.x0 + x0) * step
				fullY0 := (subband.y0 + y0) * step
				fullX1 := (subband.x0 + x1) * step
				fullY1 := (subband.y0 + y1) * step
				mask = e.roiMasks[compIdx].Downsample(fullX0, fullY0, fullX1, fullY1, step)
			}

			codeBlocks = append(codeBlocks, codeBlockInfo{
				compIdx:  compIdx,
				data:     cbData,
				width:    actualWidth,
				height:   actualHeight,
				globalX0: globalX0,
				globalY0: globalY0,
				cbx:      cbx,
				cby:      cby,
				scale:    subband.scale,
				resLevel: subband.res,
				band:     subband.band,
				mask:     mask,
			})
		}
	}

	return codeBlocks
}

// encodeCodeBlock encodes a single code-block using T1 EBCOT encoder
func (e *Encoder) encodeCodeBlock(cb codeBlockInfo, _ int) *t2.PrecinctCodeBlock {
	// Use provided dimensions
	actualWidth := cb.width
	actualHeight := cb.height
	cbData := cb.data

	if e.params.Lossless {
		// Apply T1 NMSEDEC FRACBITS scaling (left shift 6 bits).
		// This matches the reference's representation for classic EBCOT T1 coding.
		for i := range cbData {
			cbData[i] <<= t1NMSEDecFracBits
		}
	}

	cblkNumbps := e.codeBlockNumBps(cbData)
	bandNumbps := e.bandNumbps(cb.resLevel, cb.band)
	if bandNumbps <= 0 {
		bandNumbps = cblkNumbps
	}
	numPasses, zeroBitPlanes := e.codeBlockPassLayout(cblkNumbps, bandNumbps)

	// Create the reference EBCOT Tier-1 block encoder.
	blockEnc := e.newCodeBlockEncoder(actualWidth, actualHeight, cb.compIdx, cb.resLevel, cb.band, bandNumbps)
	defer releaseBlockEncoder(blockEnc)

	// ROI handling: determine style/shift/inside and apply scaling/roishift
	_, roiShift, inside := e.roiContext(cb)
	roishift := 0
	if roiShift > 0 && inside {
		// MaxShift/General Scaling: scale ROI coefficients before coding.
		if len(cb.mask) > 0 && len(cb.mask[0]) > 0 {
			applyGeneralScalingMasked(cbData, cb.mask, roiShift)
		} else {
			applyGeneralScaling(cbData, roiShift)
		}
	}

	// Create PrecinctCodeBlock structure
	pcb := &t2.PrecinctCodeBlock{
		Index:          0, // Will be set by caller if needed
		X0:             cb.globalX0,
		Y0:             cb.globalY0,
		X1:             cb.globalX0 + actualWidth,
		Y1:             cb.globalY0 + actualHeight,
		CBX:            cb.cbx,
		CBY:            cb.cby,
		Band:           cb.band,
		Included:       false, // First inclusion in packet
		NumPassesTotal: numPasses,
		ZeroBitPlanes:  zeroBitPlanes,
	}

	useLayered := e.rateControlled()

	if useLayered {
		return e.encodeLayeredCodeBlock(pcb, blockEnc, cbData, numPasses, roishift)
	}
	return e.encodeSingleLayerCodeBlock(pcb, blockEnc, cbData, numPasses, roishift, bandNumbps)
}

const t1NMSEDecFracBits = 6

func (e *Encoder) codeBlockNumBps(cbData []int32) int {
	rawMaxBitplane := calculateMaxBitplane(cbData)
	if rawMaxBitplane < 0 {
		return 0
	}
	cblkNumbps := rawMaxBitplane + 1
	cblkNumbps -= t1NMSEDecFracBits
	if cblkNumbps < 0 {
		return 0
	}
	return cblkNumbps
}

func (e *Encoder) codeBlockPassLayout(cblkNumbps, bandNumbps int) (numPasses, zeroBitPlanes int) {
	numPasses = 1
	if cblkNumbps > 0 {
		numPasses = (cblkNumbps * 3) - 2
	}
	zeroBitPlanes = bandNumbps - cblkNumbps
	if zeroBitPlanes < 0 {
		zeroBitPlanes = 0
	}
	return numPasses, zeroBitPlanes
}

func (e *Encoder) newCodeBlockEncoder(width, height, component, res, band, _ int) blockEncoder {
	blockEnc, _ := blockEncoderPool.Get().(*t1.Encoder)
	if blockEnc == nil {
		blockEnc = t1.NewT1Encoder(width, height, 0)
	} else {
		blockEnc.Reset(width, height)
	}
	blockEnc.SetOrientation(band)
	blockEnc.SetNMSEDecFractionalBits(t1NMSEDecFracBits)
	if e.params.Lossless {
		level := e.params.NumLevels - res
		norm := quant.DWTNorm53(level, band)
		weight := norm * norm / 8192.0
		blockEnc.SetDistortionWeight(weight)
	} else {
		step := e.runtimeStepForBand(res, band)
		level := e.params.NumLevels - res
		mctNorm := 1.0
		if e.irreversibleMCTData != nil {
			mctNorm = irreversibleMCTNorm(component)
		}
		log2Gain := 0
		if band == 3 {
			log2Gain = 2
		} else if band != 0 {
			log2Gain = 1
		}
		blockEnc.SetDistortionParameters(mctNorm, quant.DWTNorm97(level, band), step, log2Gain)
	}
	return blockEnc
}

func irreversibleMCTNorm(component int) float64 {
	// mct_norms_real in the reference's mct.c.
	const defaultNorm = 1.0
	var norms = [...]float64{1.732, 1.805, 1.573}
	if component < 0 || component >= len(norms) {
		return defaultNorm
	}
	return norms[component]
}

func (e *Encoder) runtimeStepForBand(res, band int) float64 {
	quantParams := e.lossyQuantizationParams()
	steps := quant.RuntimeQuantizationSteps(quantParams.EncodedSteps, e.params.NumLevels, e.params.BitDepth)
	idx := subbandIndexForResolutionBand(e.params.NumLevels, res, band)
	if idx < 0 || idx >= len(steps) {
		return 1.0
	}
	return steps[idx]
}

func subbandIndexForResolutionBand(numLevels, res, band int) int {
	if res == 0 {
		return 0
	}
	if res < 0 || res > numLevels || band < 1 || band > 3 {
		return -1
	}
	return 1 + (res-1)*3 + (band - 1)
}

func blockDistortionWeight(lossless bool, level, orient int, stepSize float64) float64 {
	if lossless {
		norm := quant.DWTNorm53(level, orient)
		return norm * norm / 8192.0
	}
	if stepSize <= 0 {
		stepSize = 1.0
	}
	log2Gain := 0
	if orient == 3 {
		log2Gain = 2
	} else if orient != 0 {
		log2Gain = 1
	}
	gain := 1 << log2Gain
	adjustedStep := stepSize / float64(gain)
	weight := quant.DWTNorm97(level, orient) * adjustedStep
	return weight * weight / 8192.0
}

func (e *Encoder) layerBoundaries(numPasses int) []int {
	if e.params.NumLayers <= 1 {
		return []int{1, numPasses}
	}
	layerAlloc := rd.AllocateLayersSimple(numPasses, e.params.NumLayers, 1)
	layerBoundaries := make([]int, e.params.NumLayers)
	for layer := 0; layer < e.params.NumLayers; layer++ {
		layerBoundaries[layer] = layerAlloc.GetPassesForLayer(0, layer)
	}
	return layerBoundaries
}

func (e *Encoder) encodeLayeredCodeBlock(pcb *t2.PrecinctCodeBlock, blockEnc blockEncoder, cbData []int32, numPasses, roishift int) *t2.PrecinctCodeBlock {
	var passes []t1.PassData
	var completeData []byte
	var err error

	if t1Enc, ok := blockEnc.(*t1.Encoder); ok {
		passes, completeData, err = t1Enc.EncodeLayered(cbData, numPasses, roishift, e.layerBoundaries(numPasses), e.classicCodeBlockStyle())
	} else {
		completeData, err = blockEnc.Encode(cbData, numPasses, roishift)
		if err == nil {
			passes = []t1.PassData{{ActualBytes: len(completeData)}}
		}
	}

	if err != nil {
		encodedData := []byte{0x00}
		pcb.Data = encodedData
		pcb.LayerData = [][]byte{encodedData}
		pcb.LayerPasses = []int{1}
		return pcb
	}

	if len(passes) == 0 {
		pcb.NumPassesTotal = 0
		pcb.Data = nil
		pcb.CompleteData = completeData
		return pcb
	}

	pcb.PassLengths = make([]int, len(passes))
	for i, pass := range passes {
		pcb.PassLengths[i] = pass.Rate
	}
	pcb.Passes = passes
	pcb.CompleteData = completeData
	pcb.Data = completeData
	pcb.UseTERMALL = e.classicCodeBlockStyle()&0x04 != 0
	return pcb
}

func (e *Encoder) classicCodeBlockStyle() uint8 {
	return 0
}

func (e *Encoder) encodeSingleLayerCodeBlock(pcb *t2.PrecinctCodeBlock, blockEnc blockEncoder, cbData []int32, numPasses, roishift, bandNumbps int) *t2.PrecinctCodeBlock {
	encodedData, err := blockEnc.Encode(cbData, numPasses, roishift)
	if err != nil {
		// Return minimal code-block on error
		encodedData = []byte{0x00}
		numPasses = 1
		pcb.NumPassesTotal = numPasses
		pcb.ZeroBitPlanes = bandNumbps
	}
	pcb.Data = encodedData

	return pcb
}

// roiShiftForCodeBlock returns the MaxShift value for ROI blocks.
func (e *Encoder) roiShiftForCodeBlock(cb codeBlockInfo) int {
	style, shift, inside := e.roiContext(cb)
	if shift <= 0 {
		return 0
	}
	if style != 0 || !inside {
		return 0
	}
	return shift
}

// roiContext returns ROI style, shift, and whether the block intersects ROI.
func (e *Encoder) roiContext(cb codeBlockInfo) (byte, int, bool) {
	if cb.compIdx < 0 || cb.compIdx >= len(e.roiShifts) {
		return 0, 0, false
	}
	style := byte(0)
	if cb.compIdx < len(e.roiStyles) {
		style = e.roiStyles[cb.compIdx]
	}
	shift := e.roiShifts[cb.compIdx]
	if shift <= 0 {
		return style, 0, false
	}
	x0 := cb.globalX0
	y0 := cb.globalY0
	x1 := cb.globalX0 + cb.width
	y1 := cb.globalY0 + cb.height

	inside := false
	hasMask := len(cb.mask) > 0 && len(cb.mask[0]) > 0
	if hasMask {
		inside = maskAnyTrue(cb.mask)
	} else {
		rects := e.RoiRects[cb.compIdx]
		for _, rect := range rects {
			if rect.Intersects(x0, y0, x1, y1) {
				inside = true
				break
			}
		}
	}
	return style, shift, inside
}

// applyGeneralScaling multiplies coefficients in-place by 2^shift.
func applyGeneralScaling(data []int32, shift int) {
	if shift <= 0 {
		return
	}
	factor := int32(1 << shift)
	for i := range data {
		data[i] *= factor
	}
}

// applyGeneralScalingMasked multiplies only coefficients covered by mask by 2^shift.
func applyGeneralScalingMasked(data []int32, mask [][]bool, shift int) {
	if shift <= 0 || len(mask) == 0 || len(mask[0]) == 0 {
		return
	}
	factor := int32(1 << shift)
	height := len(mask)
	width := len(mask[0])
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			if mask[y][x] {
				idx := y*width + x
				if idx >= 0 && idx < len(data) {
					data[idx] *= factor
				}
			}
		}
	}
}

func maskAnyTrue(mask [][]bool) bool {
	for y := 0; y < len(mask); y++ {
		for x := 0; x < len(mask[y]); x++ {
			if mask[y][x] {
				return true
			}
		}
	}
	return false
}

// calculateMaxBitplane finds the highest bit-plane that contains a '1' bit
func calculateMaxBitplane(data []int32) int {
	maxAbs := int32(0)
	for _, val := range data {
		absVal := val
		if absVal < 0 {
			absVal = -absVal
		}
		if absVal > maxAbs {
			maxAbs = absVal
		}
	}

	if maxAbs == 0 {
		return -1
	}

	// Find highest bit set
	bitplane := 0
	for maxAbs > 0 {
		maxAbs >>= 1
		bitplane++
	}

	return bitplane - 1
}

// Helper functions

func isPowerOfTwo(n int) bool {
	return n > 0 && (n&(n-1)) == 0
}

func log2(n int) int {
	result := 0
	for n > 1 {
		n >>= 1
		result++
	}
	return result
}

// encodeQuantStepsFromFloats converts floating quantization steps to reference-encoded form.
func encodeQuantStepsFromFloats(steps []float64, bitDepth int) []uint16 {
	if len(steps) == 0 {
		return nil
	}
	encoded := make([]uint16, len(steps))
	for i, stepSize := range steps {
		encoded[i] = quant.EncodeQuantizationStep(stepSize, bitDepth)
	}
	return encoded
}

// applyDCLevelShift applies DC level shift for unsigned data
// For unsigned data: subtract 2^(bitDepth-1) to convert to signed range
func (e *Encoder) applyDCLevelShift() {
	if e.params.IsSigned {
		// Signed data - no level shift needed
		return
	}

	// Unsigned data - subtract 2^(bitDepth-1)
	shift := int32(1 << (e.params.BitDepth - 1))
	for comp := range e.data {
		for i := range e.data[comp] {
			e.data[comp][i] -= shift
		}
	}
}
