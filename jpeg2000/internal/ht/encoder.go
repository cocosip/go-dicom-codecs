package ht

import (
	"bytes"
	"encoding/binary"
	"fmt"
	j2kparams "github.com/cocosip/go-dicom-codecs/jpeg2000/internal/params"
	"math"
	"math/bits"
	"sync"

	"github.com/cocosip/go-dicom-codecs/internal/version"
	j2kstream "github.com/cocosip/go-dicom-codecs/jpeg2000/internal/codestream"
	"github.com/cocosip/go-dicom-codecs/jpeg2000/internal/colorspace"
	"github.com/cocosip/go-dicom-codecs/jpeg2000/internal/common/codestream"
	"github.com/cocosip/go-dicom-codecs/jpeg2000/internal/ht/block"
	"github.com/cocosip/go-dicom-codecs/jpeg2000/internal/j2ksimd"
	"github.com/cocosip/go-dicom-codecs/jpeg2000/internal/planepool"
	"github.com/cocosip/go-dicom-codecs/jpeg2000/internal/quant"
	"github.com/cocosip/go-dicom-codecs/jpeg2000/internal/rd"
	"github.com/cocosip/go-dicom-codecs/jpeg2000/internal/t2"
	"github.com/cocosip/go-dicom-codecs/jpeg2000/internal/wavelet"
)

type blockEncoder interface {
	Encode(coeffs []int32, numPasses int, roiShift int) ([]byte, error)
}

// DefaultEncodeParams returns default encoding parameters for lossless encoding
func DefaultEncodeParams(width, height, components, bitDepth int, isSigned bool) *j2kparams.EncodeParams {
	return &j2kparams.EncodeParams{
		Width:               width,
		Height:              height,
		Components:          components,
		BitDepth:            bitDepth,
		InputBitsAllocated:  ((bitDepth + 7) / 8) * 8,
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
		EnableMCT:           components > 1,
	}
}

// Encoder implements JPEG 2000 encoding
type Encoder struct {
	params            *j2kparams.EncodeParams
	data              [][]int32 // [component][pixel]
	irreversibleData  [][]float32
	roiShifts         []int
	RoiRects          [][]j2kparams.RoiRect // per-component rectangles
	roiStyles         []byte                // per-component Srgn value: 0=MaxShift, 1=GeneralScaling
	roiMasks          []*j2kparams.Mask     // per-component ROI mask (full-res)
	qcdReady          bool
	qcdStyle          int
	qcdGuard          int
	qcdExpn           []int
	qcdSteps          []uint16
	mainHeaderBytes   int
	numTiles          int
	planesPooled      bool // data holds planes borrowed from planepool
	transformedPooled bool // the quantized tile planes are borrowed from planepool
}

// htPlan is the HTJ2K variation of the shared codestream syntax: the RSIZ
// capability word, cblksty 0x40, EnableMCT as the colour transform rule and
// the HT subband mapping. The CAP segment is added per encoder in header().
var htPlan = j2kstream.Plan{
	RSIZ:           0x4000,
	CodeBlockStyle: 0x40,
	ColorTransform: func(p *j2kparams.EncodeParams) bool { return p.EnableMCT },
	SubbandIndex:   j2kstream.SubbandIndex,
}

// header returns the shared marker-writer state for this encoder.
func (e *Encoder) header() j2kstream.Header {
	plan := htPlan
	plan.ExtraHeader = e.writeCAP
	return j2kstream.Header{
		Params:       e.params,
		ROIShifts:    e.roiShifts,
		ROIStyles:    e.roiStyles,
		Plan:         plan,
		Quantization: e.quantizationInfo,
	}
}

// tilePlan returns the shared tile-part assembly state for this encoder.
func (e *Encoder) tilePlan() j2kstream.TilePlan {
	return j2kstream.TilePlan{
		Header:         e.header(),
		RateControlled: func() bool { return e.params.NumLayers > 1 || e.params.TargetRatio > 0 },
		OriginalBytes: func() int {
			p := e.params
			return p.Width * p.Height * p.Components * (p.InputBitsAllocated / 8)
		},
		Transform:                 e.transformTile,
		BuildPacketEncoder:        e.buildTilePacketEncoder,
		Release:                   e.releaseTransformedData,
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
	var dcShift int32
	if e.params.Lossless && !e.params.IsSigned && e.params.BitDepth > 0 {
		dcShift = int32(1) << uint(e.params.BitDepth-1)
	}
	if err := e.convertSamples(pixelData, dcShift); err != nil {
		return nil, fmt.Errorf("failed to convert pixel data: %w", err)
	}
	defer e.releaseComponentPlanes()

	e.irreversibleData = nil
	// convertPixelData already applies the lossless DC level shift in the same
	// pass that reads the samples, so there is no separate sweep to run here.
	if e.params.EnableMCT {
		if len(e.params.MCTBindings) > 0 {
			e.applyMCTBindings()
		} else if e.params.MCTMatrix != nil && len(e.params.MCTMatrix) == e.params.Components {
			e.applyCustomMCT()
		} else if e.params.Lossless && e.params.Components == 3 {
			colorspace.RCTForwardInPlace(e.data[0], e.data[1], e.data[2])
		}
	}
	if !e.params.Lossless {
		e.irreversibleData = e.prepareIrreversibleData()
		// The irreversible path reads the float planes from here on, so the
		// integer planes go back to the pool and the quantized coefficients are
		// acquired from it again instead of being allocated beside them.
		e.releaseComponentPlanes()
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
		e.data[i] = planepool.AcquireDirty(len(componentData[i]))
		copy(e.data[i], componentData[i])
	}
	e.planesPooled = true
	defer e.releaseComponentPlanes()

	e.irreversibleData = nil
	if e.params.Lossless {
		e.applyDCLevelShift()
	}
	if e.params.EnableMCT {
		if len(e.params.MCTBindings) > 0 {
			e.applyMCTBindings()
		} else if e.params.MCTMatrix != nil && len(e.params.MCTMatrix) == e.params.Components {
			e.applyCustomMCT()
		} else if e.params.Lossless && e.params.Components == 3 {
			colorspace.RCTForwardInPlace(e.data[0], e.data[1], e.data[2])
		}
	}
	if !e.params.Lossless {
		e.irreversibleData = e.prepareIrreversibleData()
		e.releaseComponentPlanes()
	}

	// Build codestream
	codestream, err := e.buildCodestream()
	if err != nil {
		return nil, fmt.Errorf("failed to build codestream: %w", err)
	}

	return codestream, nil
}

func (e *Encoder) prepareIrreversibleData() [][]float32 {
	data := make([][]float32, len(e.data))
	// The level shift and the scale belong to the component, so they are resolved
	// once instead of once per sample.
	bitDepth := e.params.BitDepth
	levelShift := int32(0)
	if !e.params.IsSigned {
		levelShift = int32(1 << (bitDepth - 1))
	}
	scale := float32(1.0 / float64(uint64(1)<<bitDepth))
	for component := range e.data {
		src := e.data[component]
		dst := planepool.AcquireFloatDirty(len(src))
		done := 0
		if j2ksimd.HasAVX2() {
			done = j2ksimd.ConvertInt32ToFloat32(dst, src, levelShift, scale)
		}
		for i := done; i < len(src); i++ {
			dst[i] = float32(src[i]-levelShift) * scale
		}
		data[component] = dst
	}
	standardICT := e.params.EnableMCT && e.params.Components == 3 &&
		len(e.params.MCTBindings) == 0 && e.params.MCTMatrix == nil
	if standardICT {
		for i := range data[0] {
			data[0][i], data[1][i], data[2][i] = colorspace.ICTForwardFloat32(
				data[0][i], data[1][i], data[2][i],
			)
		}
	}
	return data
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
	if p.InputBitsAllocated != 8 && p.InputBitsAllocated != 16 {
		return fmt.Errorf("invalid input bits allocated: %d (must be 8 or 16)", p.InputBitsAllocated)
	}
	if p.BitDepth > p.InputBitsAllocated {
		return fmt.Errorf("invalid bit depth %d for %d-bit input container", p.BitDepth, p.InputBitsAllocated)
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

// releaseIrreversiblePlanes hands the float component planes back once the tile
// transform has quantized them into the integer output.
func (e *Encoder) releaseIrreversiblePlanes() {
	for _, plane := range e.irreversibleData {
		planepool.ReleaseFloat(plane)
	}
	e.irreversibleData = nil
}

// releaseTransformedData hands the quantized tile planes back once their code
// blocks have been copied into packets. Lossless tiles point at the component
// planes, which e.data and its deferred release still own.
func (e *Encoder) releaseTransformedData(planes [][]int32) {
	if !e.transformedPooled {
		return
	}
	for _, plane := range planes {
		planepool.Release(plane)
	}
	e.transformedPooled = false
}

// convertPixelData normalizes the samples without a DC level shift, which is
// the traversal the wrapper compatibility tests pin.
func (e *Encoder) convertPixelData(pixelData []byte) error {
	return e.convertSamples(pixelData, 0)
}

// convertSamples normalizes every sample and subtracts dcShift while the value
// is in a register, so the lossless level shift costs no extra sweep.
func (e *Encoder) convertSamples(pixelData []byte, dcShift int32) error {
	p := e.params
	numPixels := p.Width * p.Height
	expectedBytes := numPixels * p.Components * (p.InputBitsAllocated / 8)

	if len(pixelData) < expectedBytes {
		return fmt.Errorf("insufficient pixel data: got %d bytes, need %d", len(pixelData), expectedBytes)
	}

	// Initialize component arrays. Every sample is rewritten below, so an
	// encoder that encodes several frames keeps the planes it already has.
	if len(e.data) != p.Components {
		e.data = make([][]int32, p.Components)
	}
	for i := range e.data {
		if cap(e.data[i]) >= numPixels {
			e.data[i] = e.data[i][:numPixels]
			continue
		}
		// The planes only live for this encode and every sample is rewritten
		// below, so they come from the scratch pool instead of the heap.
		planepool.Release(e.data[i])
		e.data[i] = planepool.AcquireDirty(numPixels)
	}
	e.planesPooled = true

	// Convert based on the input container width. BitDepth remains the
	// codestream precision and controls masking and sign extension.
	if p.InputBitsAllocated == 8 {
		// 8-bit data
		for i := 0; i < numPixels; i++ {
			for c := 0; c < p.Components; c++ {
				raw := int32(pixelData[i*p.Components+c])
				e.data[c][i] = normalizeInputSample(raw, p.BitDepth, p.IsSigned) - dcShift
			}
		}
	} else if p.Components == 1 {
		// A single component keeps the plane's own index, so the sample
		// arrives as one unaligned 16-bit load and the normalization is a
		// mask plus, for signed input, a sign-extending shift pair.
		plane := e.data[0]
		pix := pixelData[:len(plane)*2]
		mask := int32(1)<<uint(p.BitDepth) - 1
		shift := uint(0)
		if p.IsSigned {
			shift = uint(32 - p.BitDepth)
		}
		done := 0
		if j2ksimd.HasAVX2() {
			done = j2ksimd.ConvertMono16(plane, pix, mask, dcShift, shift)
		}
		for i := done; i < len(plane); i++ {
			raw := int32(binary.LittleEndian.Uint16(pix[i*2:])) & mask
			plane[i] = (raw << shift >> shift) - dcShift
		}
	} else {
		// Match the fo-dicom HT engine wrapper: each component restarts at the
		// same row offset for greater-than-8-bit input, so every component of a
		// pixel receives the same sample. One sequential pass therefore reads
		// each 16-bit word once and stores it to every plane, instead of
		// sweeping the whole image once per component.
		comps := p.Components
		planes := e.data
		for i := 0; i < numPixels; i++ {
			raw := int32(binary.LittleEndian.Uint16(pixelData[i*2:]))
			v := normalizeInputSample(raw, p.BitDepth, p.IsSigned) - dcShift
			for c := 0; c < comps; c++ {
				planes[c][i] = v
			}
		}
	}

	return nil
}

func normalizeInputSample(raw int32, bitDepth int, isSigned bool) int32 {
	rangeSize := int32(1 << bitDepth)
	value := raw & (rangeSize - 1)
	if isSigned && value >= rangeSize/2 {
		value -= rangeSize
	}
	return value
}

// buildCodestream builds the JPEG 2000 codestream
func (e *Encoder) buildCodestream() ([]byte, error) {
	// Resolve ROI (supports legacy ROI and ROIConfig)
	if err := e.resolveROI(); err != nil {
		return nil, fmt.Errorf("failed to resolve ROI: %w", err)
	}
	defer e.releaseIrreversiblePlanes()

	buf := &bytes.Buffer{}

	// SOC through MCT/MCC. The segment order is shared with the baseline
	// writer; CAP enters through the plan.
	if err := j2kstream.WriteMainHeader(buf, e.header()); err != nil {
		return nil, err
	}
	e.mainHeaderBytes = buf.Len()

	// The TLM only records tile-part lengths, so reserve it here and patch it
	// once the tiles exist. The tile parts are then written straight into the
	// codestream instead of a second buffer that has to be copied in after.
	tlmStart := buf.Len()
	if err := e.writeTLMPlaceholder(buf); err != nil {
		return nil, fmt.Errorf("failed to write TLM: %w", err)
	}
	tileStart := buf.Len()
	if err := e.writeTiles(buf); err != nil {
		return nil, fmt.Errorf("failed to write HTJ2K tile-parts: %w", err)
	}
	if err := e.fillTLM(buf.Bytes()[tlmStart:], buf.Bytes()[tileStart:]); err != nil {
		return nil, fmt.Errorf("failed to write TLM: %w", err)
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

func (e *Encoder) writeCAP(buf *bytes.Buffer) error {
	capData := &bytes.Buffer{}
	capability := capabilityFlags(e.quantizationInfo(), e.params.Lossless)
	if err := binary.Write(capData, binary.BigEndian, uint32(0x00020000)); err != nil {
		return err
	}
	if err := binary.Write(capData, binary.BigEndian, capability); err != nil {
		return err
	}
	if err := binary.Write(buf, binary.BigEndian, codestream.MarkerCAP); err != nil {
		return err
	}
	if err := binary.Write(buf, binary.BigEndian, uint16(capData.Len()+2)); err != nil {
		return err
	}
	_, err := buf.Write(capData.Bytes())
	return err
}

func capabilityFlags(info j2kstream.QuantizationInfo, lossless bool) uint16 {
	magb := magnitudeBits(info)
	bp := 0
	switch {
	case magb <= 8:
	case magb < 28:
		bp = magb - 8
	default:
		bp = 13 + (magb >> 2)
	}
	capability := uint16(bp)
	if !lossless {
		capability |= 0x0020
	}
	return capability
}

func magnitudeBits(info j2kstream.QuantizationInfo) int {
	magb := 0
	if info.Style == 0 {
		for _, exponent := range info.Expn {
			magb = max(magb, exponent+info.GuardBits-1)
		}
		return magb
	}

	numDecompositions := (len(info.Expn) - 1) / 3
	for index, exponent := range info.Expn {
		level := 0
		if index > 0 {
			level = (index - 1) / 3
		}
		nb := numDecompositions - level
		magb = max(magb, exponent+info.GuardBits-nb)
	}
	return magb
}

// writeTLMPlaceholder writes the TLM segment with zeroed part lengths. The
// lengths are patched in place by fillTLM once the tile parts are written.
func (e *Encoder) writeTLMPlaceholder(buf *bytes.Buffer) error {
	parts := e.tilePartCount()
	if err := binary.Write(buf, binary.BigEndian, codestream.MarkerTLM); err != nil {
		return err
	}
	if err := binary.Write(buf, binary.BigEndian, uint16(4+parts*6)); err != nil {
		return err
	}
	// Ztlm=0 (tile index and length present), Stlm=0x60 (4-byte part length).
	if err := buf.WriteByte(0); err != nil {
		return err
	}
	if err := buf.WriteByte(0x60); err != nil {
		return err
	}
	perTile := parts / e.tileCount()
	for i := 0; i < parts; i++ {
		if err := binary.Write(buf, binary.BigEndian, uint16(i/perTile)); err != nil {
			return err
		}
		if err := binary.Write(buf, binary.BigEndian, uint32(0)); err != nil {
			return err
		}
	}
	return nil
}

// fillTLM patches the reserved tile-part lengths from the tile parts written
// straight into the codestream and checks that both agree on the tile order.
func (e *Encoder) fillTLM(tlm, tileParts []byte) error {
	parts := e.tilePartCount()
	if parts == 0 || len(tlm) < 6+parts*6 {
		return fmt.Errorf("TLM reservation holds %d bytes for %d tile-parts", len(tlm), parts)
	}
	entries := tlm[6:]
	offset := 0
	for i := 0; i < parts; i++ {
		if offset+12 > len(tileParts) ||
			tileParts[offset] != 0xFF || tileParts[offset+1] != 0x90 {
			return fmt.Errorf("invalid tile-part at offset %d", offset)
		}
		length := binary.BigEndian.Uint32(tileParts[offset+6 : offset+10])
		if length < 14 || uint64(offset)+uint64(length) > uint64(len(tileParts)) {
			return fmt.Errorf("invalid tile-part length %d at offset %d", length, offset)
		}
		tileIndex := binary.BigEndian.Uint16(tileParts[offset+4 : offset+6])
		if got := binary.BigEndian.Uint16(entries[i*6 : i*6+2]); got != tileIndex {
			return fmt.Errorf("tile-part %d carries tile index %d, TLM reserved %d", i, tileIndex, got)
		}
		binary.BigEndian.PutUint32(entries[i*6+2:i*6+6], length)
		offset += int(length)
	}
	if offset != len(tileParts) {
		return fmt.Errorf("%d trailing bytes after the last tile-part", len(tileParts)-offset)
	}
	return nil
}

func (e *Encoder) usesColorTransform() bool {
	return htPlan.ColorTransform(e.params)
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

	quantParams := quant.CalculateHTQuantizationParams(p.NumLevels, p.BitDepth, p.Lossless, e.usesColorTransform())
	info.Style = quantParams.Style
	info.GuardBits = quantParams.GuardBits
	info.Steps = quantParams.EncodedSteps
	if p.Lossless {
		info.Expn = make([]int, len(info.Steps))
		for i, step := range info.Steps {
			info.Expn[i] = int(step >> 3)
		}
	} else {
		info.Expn = make([]int, len(info.Steps))
		for i, step := range info.Steps {
			info.Expn[i] = int(step >> 11)
		}
	}

	e.qcdReady = true
	e.qcdStyle = info.Style
	e.qcdGuard = info.GuardBits
	e.qcdExpn = info.Expn
	e.qcdSteps = info.Steps

	return info
}

func (e *Encoder) bandNumbps(res, band int) int {
	return j2kstream.BandNumbps(e.quantizationInfo(), e.params.NumLevels, res, band, htPlan.SubbandIndex)
}

// DefaultComment returns the COM marker text written when EncodeParams.Comment
// is empty.
func DefaultComment() string { return version.Comment() }

// writeTileRGN writes ROI marker segments in tile-part header.
// This allows tile-specific ROI information (optional enhancement).
func (e *Encoder) writeTileRGN(buf *bytes.Buffer) error {
	return j2kstream.WriteRGN(buf, e.header())
}

// tileGrid returns the tile geometry and tile count of the codestream.
func (e *Encoder) tileGrid() (tileWidth, tileHeight, numTilesX, numTiles int) {
	p := e.params
	tileWidth = p.TileWidth
	tileHeight = p.TileHeight
	if tileWidth == 0 {
		tileWidth = p.Width
	}
	if tileHeight == 0 {
		tileHeight = p.Height
	}
	numTilesX = (p.Width + tileWidth - 1) / tileWidth
	numTilesY := (p.Height + tileHeight - 1) / tileHeight
	return tileWidth, tileHeight, numTilesX, numTilesX * numTilesY
}

// tileCount returns the number of tiles the codestream carries.
func (e *Encoder) tileCount() int {
	_, _, _, numTiles := e.tileGrid()
	return numTiles
}

// tilePartCount returns the number of tile parts the TLM will list. The global
// rate-distortion path writes one part per tile; the regular path writes one
// part per resolution.
func (e *Encoder) tilePartCount() int {
	numTiles := e.tileCount()
	if e.usesGlobalRateDistortion() {
		return numTiles
	}
	return numTiles * (e.params.NumLevels + 1)
}

// usesGlobalRateDistortion reports whether rate control spans all tiles, which
// makes the writer emit one tile part per tile instead of one per resolution.
func (e *Encoder) usesGlobalRateDistortion() bool {
	return e.tileCount() > 1 && (e.params.NumLayers > 1 || e.params.TargetRatio > 0)
}

// writeTiles writes all tile data
func (e *Encoder) writeTiles(buf *bytes.Buffer) error {
	_, _, _, e.numTiles = j2kstream.TileGrid(e.params)
	return j2kstream.WriteTiles(buf, e.tilePlan())
}

// writeTile writes a single tile
func (e *Encoder) writeTile(buf *bytes.Buffer, tileIdx, x0, y0, width, height int) error {
	transformedData := e.transformTile(x0, y0, width, height)
	defer e.releaseTransformedData(transformedData)
	return e.writeHTJ2KTileParts(buf, tileIdx, e.encodeTilePackets(transformedData, width, height))
}

func (e *Encoder) writeHTJ2KTileParts(buf *bytes.Buffer, tileIdx int, packets []t2.Packet) error {
	partCount := e.params.NumLevels + 1
	if tileIdx > math.MaxUint16 || partCount > math.MaxUint8 {
		return fmt.Errorf("tile %d/%d is outside the SOT range", tileIdx, partCount)
	}
	partData := make([]int, partCount)
	for i := range packets {
		if packets[i].ResolutionLevel < 0 || packets[i].ResolutionLevel >= partCount {
			return fmt.Errorf("packet resolution %d is outside HTJ2K tile-part range", packets[i].ResolutionLevel)
		}
		partData[packets[i].ResolutionLevel] += len(packets[i].Header) + rd.PacketLen(packets[i])
	}

	tileHeader := &bytes.Buffer{}
	if err := e.writeTileRGN(tileHeader); err != nil {
		return fmt.Errorf("failed to write tile-part RGN: %w", err)
	}

	// One tile part per resolution, each a single SOT/header/SOD/data run. The
	// packet payload is streamed in place, so nothing in between copies it.
	total := tileHeader.Len()
	for _, n := range partData {
		total += 14 + n
	}
	buf.Grow(total)

	for partIndex, dataLen := range partData {
		header := []byte(nil)
		if partIndex == 0 {
			header = tileHeader.Bytes()
		}
		length := 14 + len(header) + dataLen
		if uint64(length) > math.MaxUint32 {
			return fmt.Errorf("tile-part length %d is outside uint32 range", length)
		}
		_ = binary.Write(buf, binary.BigEndian, codestream.MarkerSOT)
		_ = binary.Write(buf, binary.BigEndian, uint16(10)) // Lsot
		_ = binary.Write(buf, binary.BigEndian, uint16(tileIdx))
		_ = binary.Write(buf, binary.BigEndian, uint32(length))
		_ = binary.Write(buf, binary.BigEndian, uint8(partIndex))
		_ = binary.Write(buf, binary.BigEndian, uint8(partCount))
		if _, err := buf.Write(header); err != nil {
			return err
		}
		_ = binary.Write(buf, binary.BigEndian, codestream.MarkerSOD)
		for i := range packets {
			if packets[i].ResolutionLevel != partIndex {
				continue
			}
			if _, err := buf.Write(packets[i].Header); err != nil {
				return err
			}
			for j := range packets[i].CodeBlockIncls {
				if !packets[i].CodeBlockIncls[j].Included {
					continue
				}
				if _, err := buf.Write(packets[i].CodeBlockIncls[j].Data); err != nil {
					return err
				}
			}
		}
	}
	return nil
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
	// A tile that covers the whole component needs no private copy: the tile
	// transform runs in place and the component is not read again, so the copy
	// only cost an allocation as large as the component.
	inPlace := x0 == 0 && y0 == 0 && width == e.params.Width && height == e.params.Height
	if e.irreversibleData != nil {
		tileData := make([][]float32, e.params.Components)
		for c := range tileData {
			if inPlace {
				tileData[c] = e.irreversibleData[c]
				continue
			}
			tileData[c] = planepool.AcquireFloatDirty(width * height)
			for ty := 0; ty < height; ty++ {
				srcIdx := (y0+ty)*e.params.Width + x0
				dstIdx := ty * width
				copy(tileData[c][dstIdx:dstIdx+width], e.irreversibleData[c][srcIdx:srcIdx+width])
			}
		}
		transformed := e.applyIrreversibleWaveletTransform(tileData, width, height, x0, y0)
		if !inPlace {
			for _, plane := range tileData {
				planepool.ReleaseFloat(plane)
			}
		}
		return transformed
	}

	tileData := make([][]int32, e.params.Components)
	for c := range tileData {
		if inPlace {
			tileData[c] = e.data[c]
			continue
		}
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
	transformed := make([][]int32, len(tileData))
	quantization := e.quantizationInfo()
	subbands := irreversibleSubbands(e.params.NumLevels, width, height, x0, y0)
	for c := 0; c < len(tileData); c++ {
		if e.params.NumLevels > 0 {
			wavelet.ForwardMultilevel97Float32WithParity(tileData[c], width, height, e.params.NumLevels, x0, y0, wavelet.HT97)
		}
		transformed[c] = quant.ApplyIrreversibleQuantization(
			tileData[c], width, subbands, quantization.Steps, quantization.GuardBits,
		)
	}
	e.transformedPooled = true
	return transformed
}

// irreversibleSubbands lists the subband rectangles in reference subband order
// so the per-band QCD state can be indexed.
func irreversibleSubbands(numLevels, width, height, x0, y0 int) []quant.Subband {
	subbands := make([]quant.Subband, 0, 3*numLevels+1)
	for res := 0; res <= numLevels; res++ {
		for _, b := range bandInfosForResolution(width, height, x0, y0, numLevels, res) {
			subbands = append(subbands, quant.Subband{
				Index:   j2kstream.SubbandIndex(numLevels, res, b.band),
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
	packetEnc.SetStreamedPacketBody(true)
	packetEnc.SetHTHeaders(true)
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
					releaseCodeBlockData(cb.data)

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

func (e *Encoder) encodeTilePackets(tileData [][]int32, width, height int) []t2.Packet {
	packetEnc, allBlocks := e.buildTilePacketEncoder(tileData, width, height)

	// Apply rate-distortion optimized allocation (PCRD) if layered or TargetRatio is requested.
	if e.params.NumLayers > 1 || e.params.TargetRatio > 0 {
		origBytes := e.params.Width * e.params.Height * e.params.Components * (e.params.InputBitsAllocated / 8)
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
	total := 0
	for i := range packets {
		total += len(packets[i].Header) + rd.PacketLen(packets[i])
	}
	buf := bytes.NewBuffer(make([]byte, 0, total))
	for i := range packets {
		// Header already contains reference-style bit stuffing.
		buf.Write(packets[i].Header)
		// Body is raw code-block data (no byte stuffing).
		for j := range packets[i].CodeBlockIncls {
			if packets[i].CodeBlockIncls[j].Included {
				buf.Write(packets[i].CodeBlockIncls[j].Data)
			}
		}
	}
	return buf.Bytes()
}

func (e *Encoder) estimateFixedOverheadForTiles(numTiles int) int {
	return e.header().EstimateFixedOverheadForTiles(numTiles)
}

func (e *Encoder) applyRateDistortionGlobal(blocks []*t2.PrecinctCodeBlock, packetEncs []*t2.PacketEncoder, origBytes int, numTiles int) {
	if len(blocks) == 0 {
		return
	}
	if e.params.NumLayers <= 0 {
		e.params.NumLayers = 1
	}

	if len(e.params.LayerRates) > 0 {
		// Lossless allocates from the collected pass lengths; the lossy ladder
		// keeps its measured packet-byte selection.
		var measure []*t2.PacketEncoder
		if !e.params.Lossless {
			measure = packetEncs
		}
		e.applyRateDistortionWithBudget(blocks, measure, 0)
		return
	}

	if e.params.UsePCRDOpt && e.params.TargetRatio > 0 {
		midRefine := e.params.TargetRatio >= 7.5 && e.params.TargetRatio <= 8.5
		targetTotal := float64(origBytes) / e.params.TargetRatio
		fixed := float64(e.estimateFixedOverheadForTiles(numTiles))
		if targetTotal <= fixed {
			e.applyRateDistortion(blocks, origBytes)
			return
		}
		targetData := targetTotal - fixed
		budget := targetData
		maxIter := 6
		minScale := 0.5
		maxScale := 1.5
		if midRefine {
			maxIter = 12
			minScale = 0.8
			maxScale = 1.2
		}
		for iter := 0; iter < maxIter; iter++ {
			e.applyRateDistortionWithBudget(blocks, nil, budget)
			pktBytes := 0
			for _, pe := range packetEncs {
				if pe == nil {
					continue
				}
				pe.ResetState()
				packets, err := pe.EncodePackets()
				if err != nil {
					pktBytes = 0
					break
				}
				for _, p := range packets {
					pktBytes += len(p.Header) + rd.PacketLen(p)
				}
			}
			if pktBytes == 0 {
				break
			}
			errPct := math.Abs(float64(pktBytes)-targetData) / targetData
			if errPct <= 0.05 {
				break
			}
			scale := targetData / float64(pktBytes)
			if scale < minScale {
				scale = minScale
			}
			if scale > maxScale {
				scale = maxScale
			}
			budget = budget * scale
		}
		return
	}

	e.applyRateDistortion(blocks, origBytes)
}

// applyRateDistortionWithBudget performs allocation using a target total packet-data budget in bytes.
func (e *Encoder) applyRateDistortionWithBudget(blocks []*t2.PrecinctCodeBlock, packetEncs []*t2.PacketEncoder, targetBudget float64) {
	numLayers, appendLossless := e.initRDLayerConfig()
	passesPerBlock, totalRate := e.collectRDPassesAndRate(blocks)
	budget := e.computeRDBudget(targetBudget, totalRate)
	alloc := e.computeRDLayerAllocation(passesPerBlock, blocks, packetEncs, numLayers, budget)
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

func (e *Encoder) collectRDPassesAndRate(blocks []*t2.PrecinctCodeBlock) ([][]t2.PassData, float64) {
	passesPerBlock := make([][]t2.PassData, 0, len(blocks))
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

func (e *Encoder) computeRDLayerAllocation(passesPerBlock [][]t2.PassData, blocks []*t2.PrecinctCodeBlock, packetEncs []*t2.PacketEncoder, numLayers int, budget float64) *rd.LayerAllocation {
	if len(e.params.LayerRates) > 0 {
		layerBudgets := e.layerBudgets(budget)
		var measurer rd.PacketRateMeasurer
		if len(packetEncs) > 0 {
			measurer = func(layer int, selected []int, committed [][]int) (int, error) {
				return rd.MeasureLayerSelectionBytes(packetEncs, blocks, numLayers, layer, selected, committed)
			}
		}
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
	cb.UseTERMALL = false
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

func passBytes(passes []t2.PassData, count int) int {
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

func (e *Encoder) collectPassesAndRate(blocks []*t2.PrecinctCodeBlock) ([][]t2.PassData, float64) {
	passesPerBlock := make([][]t2.PassData, 0, len(blocks))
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

func (e *Encoder) computeBudgetAndAlloc(passesPerBlock [][]t2.PassData, numLayers int, totalRate float64, origBytes int) (float64, *rd.LayerAllocation) {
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

func (e *Encoder) enforceGlobalBudget(alloc *rd.LayerAllocation, passesPerBlock [][]t2.PassData, numLayers int, totalRate, budget float64) {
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
			cbData := acquireCodeBlockData(actualWidth * actualHeight)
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

// encodeCodeBlock encodes one HT engine cleanup pass.
func (e *Encoder) encodeCodeBlock(cb codeBlockInfo, _ int) *t2.PrecinctCodeBlock {
	// Use provided dimensions
	actualWidth := cb.width
	actualHeight := cb.height
	cbData := cb.data

	cblkNumbps := e.codeBlockNumBps(cbData)
	bandNumbps := e.bandNumbps(cb.resLevel, cb.band)
	if bandNumbps <= 0 {
		bandNumbps = cblkNumbps
	}
	numPasses, zeroBitPlanes := e.codeBlockPassLayout(cblkNumbps, bandNumbps)

	blockEnc := e.newCodeBlockEncoder(actualWidth, actualHeight, bandNumbps)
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

	return e.encodeSingleLayerCodeBlock(pcb, blockEnc, cbData, numPasses, roishift, bandNumbps, zeroBitPlanes)
}

func (e *Encoder) codeBlockNumBps(cbData []int32) int {
	rawMaxBitplane := calculateMaxBitplane(cbData)
	if rawMaxBitplane < 0 {
		return 0
	}
	cblkNumbps := rawMaxBitplane + 1
	if cblkNumbps < 0 {
		return 0
	}
	return cblkNumbps
}

func (e *Encoder) codeBlockPassLayout(cblkNumbps, bandNumbps int) (numPasses, zeroBitPlanes int) {
	numPasses = 1
	zeroBitPlanes = bandNumbps - 1
	if zeroBitPlanes < 0 {
		zeroBitPlanes = 0
	}
	if cblkNumbps == 0 {
		numPasses = 0
	}
	return numPasses, zeroBitPlanes
}

// codeBlockDataPool recycles the coefficient buffer that holds one code block
// while it is partitioned out of its subband and encoded.
var codeBlockDataPool sync.Pool

// acquireCodeBlockData returns a zeroed buffer of n coefficients.
func acquireCodeBlockData(n int) []int32 {
	if buf, ok := codeBlockDataPool.Get().([]int32); ok && cap(buf) >= n {
		buf = buf[:n]
		clear(buf)
		return buf
	}
	return make([]int32, n)
}

// releaseCodeBlockData hands a coefficient buffer back once its code block has
// been encoded.
func releaseCodeBlockData(buf []int32) {
	if cap(buf) > 0 {
		//nolint:staticcheck // The pool hands slices straight to the caller, so
		// boxing one slice header per release beats threading a pointer through
		// every acquire and release site.
		codeBlockDataPool.Put(buf[:0])
	}
}

// blockEncoderPool recycles HTJ2K block encoders. Each one keeps the buffers a
// cleanup pass needs, so a tile's code blocks share them instead of allocating
// a word array and three codeword buffers per block.
var blockEncoderPool sync.Pool

// releaseBlockEncoder returns a block encoder to the pool once its codewords
// have been copied into the packet.
func releaseBlockEncoder(enc *block.Encoder) {
	blockEncoderPool.Put(enc)
}

func (e *Encoder) newCodeBlockEncoder(width, height, bandNumbps int) *block.Encoder {
	blockEnc, _ := blockEncoderPool.Get().(*block.Encoder)
	if blockEnc == nil {
		blockEnc = block.NewEncoder(width, height)
	} else {
		blockEnc.Reset(width, height)
	}
	blockEnc.SetKMax(bandNumbps)
	blockEnc.SetIrreversible(!e.params.Lossless)
	return blockEnc
}

func (e *Encoder) encodeSingleLayerCodeBlock(pcb *t2.PrecinctCodeBlock, blockEnc blockEncoder, cbData []int32, numPasses, roishift, bandNumbps, zeroBitPlanes int) *t2.PrecinctCodeBlock {
	if numPasses == 0 {
		pcb.NumPassesTotal = 0
		pcb.ZeroBitPlanes = zeroBitPlanes
		pcb.Data = nil
		return pcb
	}
	encodedData, err := blockEnc.Encode(cbData, numPasses, roishift)
	if err != nil {
		// Return minimal code-block on error
		encodedData = []byte{0x00}
		numPasses = 1
		zeroBitPlanes = bandNumbps
		pcb.NumPassesTotal = numPasses
		pcb.ZeroBitPlanes = zeroBitPlanes
	}
	pcb.Data = encodedData

	return pcb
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
	maxAbs := j2ksimd.MaxAbs(data)
	if maxAbs == 0 {
		return -1
	}

	// Find highest bit set
	return bits.Len32(uint32(maxAbs)) - 1
}

// Helper functions

func isPowerOfTwo(n int) bool {
	return n > 0 && (n&(n-1)) == 0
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
