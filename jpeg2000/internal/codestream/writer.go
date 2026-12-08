package codestream

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"

	"github.com/cocosip/go-dicom-codecs/internal/version"
	cs "github.com/cocosip/go-dicom-codecs/jpeg2000/internal/common/codestream"
	j2kparams "github.com/cocosip/go-dicom-codecs/jpeg2000/internal/params"
)

// QuantizationInfo is the QCD payload a codec family derives. The two families
// derive it differently (baseline from bit depth and the lossless log2 gain,
// HTJ2K through the HT engine derivation), so the derivation stays with the
// engine and only the encoding is shared.
type QuantizationInfo struct {
	Style     int
	GuardBits int
	Expn      []int
	Steps     []uint16
}

// Plan carries the codec family divergences of the marker segments. The zero
// value is the baseline JPEG 2000 plan.
type Plan struct {
	// RSIZ is the SIZ capability word: 0 for baseline, 0x4000 for HTJ2K.
	RSIZ uint16
	// CodeBlockStyle is the COD SPcod code-block style byte: 0 for baseline,
	// 0x40 for the HTJ2K code-block style.
	CodeBlockStyle uint8
	// ColorTransform reports whether COD signals a multiple component
	// transform for these parameters.
	ColorTransform func(*j2kparams.EncodeParams) bool
	// SubbandIndex maps a (resolution, band) pair to its QCD subband position.
	SubbandIndex func(numLevels, res, band int) int
	// ExtraHeader writes family-only main-header segments immediately after
	// SIZ. HTJ2K uses it for CAP; baseline leaves it nil.
	ExtraHeader func(*bytes.Buffer) error
}

// Header carries the encoder state the shared marker writers need.
type Header struct {
	Params       *j2kparams.EncodeParams
	ROIShifts    []int
	ROIStyles    []byte
	Plan         Plan
	Quantization func() QuantizationInfo
}

// WriteMainHeader writes SOC through the MCT/MCC segments. Family-only
// segments after SIZ (HTJ2K CAP) go through Plan.ExtraHeader, so the marker
// order is defined once.
func WriteMainHeader(buf *bytes.Buffer, h Header) error {
	if err := binary.Write(buf, binary.BigEndian, cs.MarkerSOC); err != nil {
		return err
	}
	if err := WriteSIZ(buf, h); err != nil {
		return fmt.Errorf("failed to write SIZ: %w", err)
	}
	if h.Plan.ExtraHeader != nil {
		if err := h.Plan.ExtraHeader(buf); err != nil {
			return err
		}
	}
	if err := WriteCOD(buf, h); err != nil {
		return fmt.Errorf("failed to write COD: %w", err)
	}
	if err := WriteQCD(buf, h); err != nil {
		return fmt.Errorf("failed to write QCD: %w", err)
	}
	if err := WriteVersionCOM(buf, h); err != nil {
		return fmt.Errorf("failed to write version COM: %w", err)
	}
	if err := WriteRGN(buf, h); err != nil {
		return fmt.Errorf("failed to write RGN: %w", err)
	}
	if err := WriteCOM(buf, h); err != nil {
		return fmt.Errorf("failed to write COM: %w", err)
	}
	if err := WriteMCTAndMCC(buf, h); err != nil {
		return fmt.Errorf("failed to write MCT/MCC: %w", err)
	}
	return nil
}

// WriteSIZ writes the SIZ (Image and Tile Size) segment.
func WriteSIZ(buf *bytes.Buffer, h Header) error {
	p := h.Params

	sizData := &bytes.Buffer{}

	if err := binary.Write(sizData, binary.BigEndian, h.Plan.RSIZ); err != nil {
		return err
	}

	// Xsiz, Ysiz - Image size
	if err := binary.Write(sizData, binary.BigEndian, uint32(p.Width)); err != nil {
		return err
	}
	if err := binary.Write(sizData, binary.BigEndian, uint32(p.Height)); err != nil {
		return err
	}

	// XOsiz, YOsiz - Image offset
	if err := binary.Write(sizData, binary.BigEndian, uint32(0)); err != nil {
		return err
	}
	if err := binary.Write(sizData, binary.BigEndian, uint32(0)); err != nil {
		return err
	}

	// XTsiz, YTsiz - Tile size
	tileWidth := p.TileWidth
	tileHeight := p.TileHeight
	if tileWidth == 0 {
		tileWidth = p.Width
	}
	if tileHeight == 0 {
		tileHeight = p.Height
	}
	if err := binary.Write(sizData, binary.BigEndian, uint32(tileWidth)); err != nil {
		return err
	}
	if err := binary.Write(sizData, binary.BigEndian, uint32(tileHeight)); err != nil {
		return err
	}

	// XTOsiz, YTOsiz - Tile offset
	if err := binary.Write(sizData, binary.BigEndian, uint32(0)); err != nil {
		return err
	}
	if err := binary.Write(sizData, binary.BigEndian, uint32(0)); err != nil {
		return err
	}

	// Csiz - Number of components
	if err := binary.Write(sizData, binary.BigEndian, uint16(p.Components)); err != nil {
		return err
	}

	// Component information
	ssiz := uint8(p.BitDepth - 1)
	if p.IsSigned {
		ssiz |= 0x80
	}
	for i := 0; i < p.Components; i++ {
		if err := binary.Write(sizData, binary.BigEndian, ssiz); err != nil {
			return err
		}
		if err := binary.Write(sizData, binary.BigEndian, uint8(1)); err != nil {
			return err
		}
		if err := binary.Write(sizData, binary.BigEndian, uint8(1)); err != nil {
			return err
		}
	}

	// Write marker and length
	if err := binary.Write(buf, binary.BigEndian, cs.MarkerSIZ); err != nil {
		return err
	}
	if err := binary.Write(buf, binary.BigEndian, uint16(sizData.Len()+2)); err != nil {
		return err
	}
	if _, err := buf.Write(sizData.Bytes()); err != nil {
		return err
	}

	return nil
}

// WriteCOD writes the COD (Coding Style Default) segment.
func WriteCOD(buf *bytes.Buffer, h Header) error {
	p := h.Params

	codData := &bytes.Buffer{}

	// Scod - Coding style parameters
	// Bit 0: Precinct defined (1 if custom precinct sizes are used)
	scod := uint8(0)
	if p.PrecinctWidth > 0 || p.PrecinctHeight > 0 {
		scod |= 0x01 // Enable precinct sizes
	}
	if err := binary.Write(codData, binary.BigEndian, scod); err != nil {
		return err
	}

	// SGcod - Progression order and layers
	if err := binary.Write(codData, binary.BigEndian, p.ProgressionOrder); err != nil {
		return err
	}
	if err := binary.Write(codData, binary.BigEndian, uint16(p.NumLayers)); err != nil {
		return err
	}

	// MCT - Multiple component transformation (1 for RGB, 0 for grayscale)
	mct := uint8(0)
	if h.Plan.ColorTransform(p) {
		mct = 1
	}
	if err := binary.Write(codData, binary.BigEndian, mct); err != nil {
		return err
	}

	// SPcod - Decomposition levels and code-block size
	if err := binary.Write(codData, binary.BigEndian, uint8(p.NumLevels)); err != nil {
		return err
	}

	// Code-block size (log2(width) - 2, log2(height) - 2)
	cbWidthExp := uint8(log2(p.CodeBlockWidth) - 2)
	cbHeightExp := uint8(log2(p.CodeBlockHeight) - 2)
	if err := binary.Write(codData, binary.BigEndian, cbWidthExp); err != nil {
		return err
	}
	if err := binary.Write(codData, binary.BigEndian, cbHeightExp); err != nil {
		return err
	}

	if err := binary.Write(codData, binary.BigEndian, h.Plan.CodeBlockStyle); err != nil {
		return err
	}

	// Transformation (0 = 9/7 irreversible, 1 = 5/3 reversible)
	transform := uint8(1)
	if !p.Lossless {
		transform = 0
	}
	if err := binary.Write(codData, binary.BigEndian, transform); err != nil {
		return err
	}

	// Write precinct sizes if enabled (Scod bit 0 = 1)
	if scod&0x01 != 0 {
		// One precinct size per resolution level (numLevels + 1)
		numResolutions := p.NumLevels + 1
		for r := 0; r < numResolutions; r++ {
			// Calculate precinct size for this resolution level
			// Default precinct size is 2^15 (32768) if not specified
			ppx, ppy := PrecinctSizeExponents(p, r)

			// Pack PPx and PPy into single byte: PPy (high 4 bits) | PPx (low 4 bits)
			ppxppy := (ppy << 4) | ppx
			if err := binary.Write(codData, binary.BigEndian, ppxppy); err != nil {
				return err
			}
		}
	}

	// Write marker and length
	if err := binary.Write(buf, binary.BigEndian, cs.MarkerCOD); err != nil {
		return err
	}
	if err := binary.Write(buf, binary.BigEndian, uint16(codData.Len()+2)); err != nil {
		return err
	}
	if _, err := buf.Write(codData.Bytes()); err != nil {
		return err
	}

	return nil
}

// PrecinctSizeExponents returns the precinct size exponents (PPx, PPy) for a
// resolution level. ISO/IEC 15444-1 adjusts them per resolution level.
func PrecinctSizeExponents(p *j2kparams.EncodeParams, resolutionLevel int) (ppx, ppy uint8) {
	// Default precinct size is 2^15 (32768) if not specified
	precinctWidth := p.PrecinctWidth
	precinctHeight := p.PrecinctHeight

	if precinctWidth == 0 {
		precinctWidth = 1 << 15 // 32768
	}
	if precinctHeight == 0 {
		precinctHeight = 1 << 15 // 32768
	}

	// Calculate exponents (log2)
	ppx = uint8(log2(precinctWidth))
	ppy = uint8(log2(precinctHeight))

	customPrecincts := p.PrecinctWidth > 0 || p.PrecinctHeight > 0
	if customPrecincts {
		// reference scales precinct sizes down by 2 for each lower resolution.
		shift := p.NumLevels - resolutionLevel
		if shift < 0 {
			shift = 0
		}
		if shift > 0 {
			ppxInt := int(ppx) - shift
			if ppxInt < 0 {
				ppxInt = 0
			}
			ppyInt := int(ppy) - shift
			if ppyInt < 0 {
				ppyInt = 0
			}
			ppx = uint8(ppxInt)
			ppy = uint8(ppyInt)
		}
	}

	// PPx and PPy must be at least 0 (meaning 2^0 = 1 pixel minimum)
	// and at most 15 (meaning 2^15 = 32768 pixels maximum)
	if ppx > 15 {
		ppx = 15
	}
	if ppy > 15 {
		ppy = 15
	}

	return ppx, ppy
}

// SubbandIndex maps a (resolution, band) pair to the QCD subband position.
// Band 0 is the lowest resolution LL band; bands 1-3 are HL, LH, HH.
func SubbandIndex(numLevels, res, band int) int {
	if res < 0 || res > numLevels {
		return -1
	}
	if res == 0 {
		if band != 0 {
			return -1
		}
		return 0
	}
	if band < 1 || band > 3 {
		return -1
	}
	return 1 + (res-1)*3 + (band - 1)
}

// BandNumbps returns the number of bit planes of a subband, derived from the
// QCD exponents and guard bits.
func BandNumbps(info QuantizationInfo, numLevels, res, band int, subbandIndex func(numLevels, res, band int) int) int {
	idx := subbandIndex(numLevels, res, band)
	if idx < 0 || idx >= len(info.Expn) {
		return 0
	}
	return info.Expn[idx] + info.GuardBits - 1
}

// WriteQCD writes the QCD (Quantization Default) segment.
func WriteQCD(buf *bytes.Buffer, h Header) error {
	info := h.Quantization()

	qcdData := &bytes.Buffer{}

	if h.Params.Lossless {
		// Lossless mode: no quantization (style 0)
		// Sqcd - bits 0-4: quantization type, bits 5-7: guard bits
		// Match reference: qntsty + (numgbits << 5)
		sqcd := uint8(info.GuardBits << 5)
		if err := binary.Write(qcdData, binary.BigEndian, sqcd); err != nil {
			return err
		}

		// SPqcd - Quantization step size for each subband
		// For lossless: exponent only (8 bits), no mantissa
		// Values are shifted left by 3 bits when encoded
		for _, expn := range info.Expn {
			if err := binary.Write(qcdData, binary.BigEndian, uint8(expn<<3)); err != nil {
				return err
			}
		}
	} else {
		// Lossy mode: scalar expounded quantization (style 2)
		// Sqcd - bits 0-4: quantization type (2 = scalar expounded), bits 5-7: guard bits
		sqcd := uint8((info.GuardBits << 5) | (info.Style & 0x1F))
		if err := binary.Write(qcdData, binary.BigEndian, sqcd); err != nil {
			return err
		}

		// SPqcd - Quantization step sizes for each subband
		// For scalar expounded: 16-bit value per subband (5-bit exponent, 11-bit mantissa)
		for _, encodedStep := range info.Steps {
			_ = binary.Write(qcdData, binary.BigEndian, encodedStep)
		}
	}

	// Write marker and length
	if err := binary.Write(buf, binary.BigEndian, cs.MarkerQCD); err != nil {
		return err
	}
	if err := binary.Write(buf, binary.BigEndian, uint16(qcdData.Len()+2)); err != nil {
		return err
	}
	if _, err := buf.Write(qcdData.Bytes()); err != nil {
		return err
	}

	return nil
}

// WriteRGN writes ROI (Region of Interest) marker segments.
// Baseline: MaxShift, one RGN per component, Crgn fits in 1 byte. The same
// segments are used in the main header and in tile-part headers.
func WriteRGN(buf *bytes.Buffer, h Header) error {
	if len(h.ROIShifts) == 0 {
		return nil
	}

	for comp := 0; comp < h.Params.Components; comp++ {
		shift := 0
		if comp < len(h.ROIShifts) {
			shift = h.ROIShifts[comp]
		}
		if shift <= 0 {
			continue
		}

		style := byte(0)
		if comp < len(h.ROIStyles) {
			style = h.ROIStyles[comp]
		}

		segment := &bytes.Buffer{}
		// Lrgn = 5 (length includes itself)
		_ = binary.Write(segment, binary.BigEndian, uint16(5))
		segment.WriteByte(byte(comp))  // Crgn
		segment.WriteByte(style)       // Srgn: 0 = MaxShift, 1 = General Scaling
		segment.WriteByte(byte(shift)) // SPrgn

		if err := binary.Write(buf, binary.BigEndian, cs.MarkerRGN); err != nil {
			return err
		}
		if _, err := buf.Write(segment.Bytes()); err != nil {
			return err
		}
	}

	return nil
}

// WriteVersionCOM writes a COM (Comment) marker with version information.
// This matches the reference's behavior of including a version string.
func WriteVersionCOM(buf *bytes.Buffer, h Header) error {
	text := h.Params.Comment
	if text == "" {
		text = version.Comment()
	}
	// The COM length is a 16-bit field covering itself and Rcom.
	if len(text) > 65531 {
		return fmt.Errorf("comment is too long for a COM segment")
	}

	data := &bytes.Buffer{}

	// Rcom = 0x0001 (Binary data, Latin alphabet)
	if err := binary.Write(data, binary.BigEndian, uint16(0x0001)); err != nil {
		return err
	}

	// Comment text
	data.WriteString(text)

	// Write marker and length
	if err := binary.Write(buf, binary.BigEndian, cs.MarkerCOM); err != nil {
		return err
	}
	if err := binary.Write(buf, binary.BigEndian, uint16(data.Len()+2)); err != nil {
		return err
	}
	if _, err := buf.Write(data.Bytes()); err != nil {
		return err
	}

	return nil
}

// WriteCOM writes a COM (Comment) marker with private ROI metadata.
// This allows the decoder to reconstruct ROI geometry without external
// parameters.
// Format: Magic("JP2ROI") + Version(1) + ROI count + ROI geometries
func WriteCOM(buf *bytes.Buffer, h Header) error {
	// Only write COM if we have ROI configuration
	if h.Params.ROIConfig == nil || h.Params.ROIConfig.IsEmpty() {
		return nil
	}

	p := h.Params
	data := &bytes.Buffer{}

	// Magic string: "JP2ROI" (6 bytes)
	data.WriteString("JP2ROI")

	// Version: 1 (1 byte)
	data.WriteByte(1)

	// Number of ROI regions (2 bytes)
	_ = binary.Write(data, binary.BigEndian, uint16(len(p.ROIConfig.ROIs)))

	// Encode each ROI region
	for _, roi := range p.ROIConfig.ROIs {
		// Shape type: 0=Rectangle, 1=Polygon, 2=Mask (1 byte)
		var shapeType byte
		if roi.Rect != nil {
			shapeType = 0
		} else if len(roi.Polygon) > 0 {
			shapeType = 1
		} else if roi.MaskData != nil {
			shapeType = 2
		}
		data.WriteByte(shapeType)

		// Number of components (1 byte)
		numComps := len(roi.Components)
		if numComps == 0 {
			numComps = p.Components // All components
		}
		data.WriteByte(byte(numComps))

		// Component indices
		if len(roi.Components) > 0 {
			for _, comp := range roi.Components {
				data.WriteByte(byte(comp))
			}
		} else {
			// All components
			for c := 0; c < p.Components; c++ {
				data.WriteByte(byte(c))
			}
		}

		// Geometry data based on shape type
		switch shapeType {
		case 0: // Rectangle
			_ = binary.Write(data, binary.BigEndian, uint32(roi.Rect.X0))
			_ = binary.Write(data, binary.BigEndian, uint32(roi.Rect.Y0))
			_ = binary.Write(data, binary.BigEndian, uint32(roi.Rect.X0+roi.Rect.Width))
			_ = binary.Write(data, binary.BigEndian, uint32(roi.Rect.Y0+roi.Rect.Height))
		case 1: // Polygon
			_ = binary.Write(data, binary.BigEndian, uint16(len(roi.Polygon)))
			for _, pt := range roi.Polygon {
				_ = binary.Write(data, binary.BigEndian, uint32(pt.X))
				_ = binary.Write(data, binary.BigEndian, uint32(pt.Y))
			}
		case 2: // Mask (don't store raw mask, too large - store dimensions only as placeholder)
			_ = binary.Write(data, binary.BigEndian, uint32(roi.MaskWidth))
			_ = binary.Write(data, binary.BigEndian, uint32(roi.MaskHeight))
			// Note: Actual mask data not stored in COM (too large)
			// Decoder needs external mask or should use rectangle/polygon instead
		}
	}

	// Write COM marker
	if err := binary.Write(buf, binary.BigEndian, cs.MarkerCOM); err != nil {
		return err
	}

	// Write length (2 bytes for length itself + 2 bytes for Rcom + data)
	length := uint16(2 + 2 + data.Len())
	if err := binary.Write(buf, binary.BigEndian, length); err != nil {
		return err
	}

	// Write Rcom (Registration value): 0x0001 for binary data (ISO/IEC 8859-15)
	// We use 0x0000 for private binary format
	if err := binary.Write(buf, binary.BigEndian, uint16(0x0000)); err != nil {
		return err
	}

	// Write data
	if _, err := buf.Write(data.Bytes()); err != nil {
		return err
	}

	return nil
}

// WriteMCTAndMCC writes the Part 2 MCT, MCC and MCO segments.
func WriteMCTAndMCC(buf *bytes.Buffer, h Header) error {
	p := h.Params
	var bindings []j2kparams.MCTBindingParams
	if len(p.MCTBindings) > 0 {
		bindings = p.MCTBindings
	} else if p.MCTMatrix != nil && len(p.MCTMatrix) == p.Components {
		compIDs := make([]uint16, p.Components)
		for i := range compIDs {
			compIDs[i] = uint16(i)
		}
		b := j2kparams.MCTBindingParams{
			ComponentIDs: compIDs,
			Matrix:       p.MCTMatrix,
			Inverse:      p.InverseMCTMatrix,
			Offsets:      p.MCTOffsets,
			ElementType:  p.MCTMatrixElementType,
		}
		if p.MCTReversible {
			b.MCOPrecision = 1
		}
		bindings = []j2kparams.MCTBindingParams{b}
	} else {
		return nil
	}
	type mctRecord struct {
		index       uint8
		elementType cs.MCTElementType
		arrayType   cs.MCTArrayType
		data        []byte
	}
	type mccRecord struct {
		index       uint8
		compIDs     []uint16
		reversible  bool
		decoIndex   uint8
		offsetIndex uint8
	}
	var mctRecords []mctRecord
	var mccRecords []mccRecord
	nextID := uint8(1)
	for _, b := range bindings {
		compIDs := b.ComponentIDs
		if len(compIDs) == 0 && p.Components > 0 {
			compIDs = make([]uint16, p.Components)
			for i := range compIDs {
				compIDs[i] = uint16(i)
			}
		}
		if len(compIDs) == 0 {
			continue
		}
		et := mapMCTElementType(b.ElementType)
		inv := b.Inverse
		if inv == nil || len(inv) != len(compIDs) {
			inv = identityMatrix(len(compIDs))
		}
		data, err := encodeMCTMatrix(inv, et)
		if err != nil {
			return err
		}
		decoIndex := nextID
		nextID++
		mctRecords = append(mctRecords, mctRecord{
			index:       decoIndex,
			elementType: et,
			arrayType:   cs.MCTArrayDecorrelate,
			data:        data,
		})
		offsetIndex := uint8(0)
		if b.Offsets != nil && len(b.Offsets) == len(compIDs) {
			offsetIndex = nextID
			nextID++
			offsetData, err := encodeMCTOffsets(b.Offsets, et)
			if err != nil {
				return err
			}
			mctRecords = append(mctRecords, mctRecord{
				index:       offsetIndex,
				elementType: et,
				arrayType:   cs.MCTArrayOffset,
				data:        offsetData,
			})
		}
		mccIndex := nextID
		nextID++
		reversible := (b.MCOPrecision & 0x1) != 0
		mccRecords = append(mccRecords, mccRecord{
			index:       mccIndex,
			compIDs:     compIDs,
			reversible:  reversible,
			decoIndex:   decoIndex,
			offsetIndex: offsetIndex,
		})
	}
	if len(mctRecords) == 0 || len(mccRecords) == 0 {
		return nil
	}
	for _, rec := range mctRecords {
		if err := writeMCTRecord(buf, rec.index, rec.arrayType, rec.elementType, rec.data); err != nil {
			return err
		}
	}
	for _, rec := range mccRecords {
		if err := writeMCCRecord(buf, rec.index, rec.compIDs, rec.reversible, rec.decoIndex, rec.offsetIndex); err != nil {
			return err
		}
	}
	order := make([]uint8, len(mccRecords))
	for i, rec := range mccRecords {
		order[i] = rec.index
	}
	if len(p.MCORecordOrder) > 0 && ValidMCOOrder(p.MCORecordOrder, order) {
		order = p.MCORecordOrder
	}
	return writeMCORecord(buf, order)
}

func mapMCTElementType(t uint8) cs.MCTElementType {
	if t == 0 {
		return cs.MCTElementInt32
	}
	return cs.MCTElementFloat32
}

func identityMatrix(size int) [][]float64 {
	mat := make([][]float64, size)
	for i := 0; i < size; i++ {
		mat[i] = make([]float64, size)
		mat[i][i] = 1
	}
	return mat
}

func encodeMCTMatrix(matrix [][]float64, et cs.MCTElementType) ([]byte, error) {
	if len(matrix) == 0 {
		return nil, fmt.Errorf("empty MCT matrix")
	}
	rows := len(matrix)
	cols := len(matrix[0])
	for _, row := range matrix {
		if len(row) != cols {
			return nil, fmt.Errorf("non-rectangular MCT matrix")
		}
	}
	if rows != cols {
		return nil, fmt.Errorf("non-square MCT matrix")
	}
	elemSize := MCTElementSize(et)
	if elemSize == 0 {
		return nil, fmt.Errorf("unsupported MCT element type %d", et)
	}
	buf := &bytes.Buffer{}
	buf.Grow(rows * cols * elemSize)
	for r := 0; r < rows; r++ {
		for c := 0; c < cols; c++ {
			switch et {
			case cs.MCTElementInt16:
				_ = binary.Write(buf, binary.BigEndian, int16(matrix[r][c]))
			case cs.MCTElementInt32:
				_ = binary.Write(buf, binary.BigEndian, int32(matrix[r][c]))
			case cs.MCTElementFloat32:
				_ = binary.Write(buf, binary.BigEndian, math.Float32bits(float32(matrix[r][c])))
			case cs.MCTElementFloat64:
				_ = binary.Write(buf, binary.BigEndian, math.Float64bits(matrix[r][c]))
			}
		}
	}
	return buf.Bytes(), nil
}

func encodeMCTOffsets(offsets []int32, et cs.MCTElementType) ([]byte, error) {
	if len(offsets) == 0 {
		return nil, fmt.Errorf("empty MCT offsets")
	}
	elemSize := MCTElementSize(et)
	if elemSize == 0 {
		return nil, fmt.Errorf("unsupported MCT element type %d", et)
	}
	buf := &bytes.Buffer{}
	buf.Grow(len(offsets) * elemSize)
	for _, off := range offsets {
		switch et {
		case cs.MCTElementInt16:
			_ = binary.Write(buf, binary.BigEndian, int16(off))
		case cs.MCTElementInt32:
			_ = binary.Write(buf, binary.BigEndian, off)
		case cs.MCTElementFloat32:
			_ = binary.Write(buf, binary.BigEndian, math.Float32bits(float32(off)))
		case cs.MCTElementFloat64:
			_ = binary.Write(buf, binary.BigEndian, math.Float64bits(float64(off)))
		}
	}
	return buf.Bytes(), nil
}

func writeMCTRecord(buf *bytes.Buffer, index uint8, arrayType cs.MCTArrayType, elementType cs.MCTElementType, data []byte) error {
	if err := binary.Write(buf, binary.BigEndian, cs.MarkerMCT); err != nil {
		return err
	}
	if err := binary.Write(buf, binary.BigEndian, uint16(8+len(data))); err != nil {
		return err
	}
	if err := binary.Write(buf, binary.BigEndian, uint16(0)); err != nil {
		return err
	}
	imct := uint16(index) | (uint16(arrayType) << 8) | (uint16(elementType) << 10)
	if err := binary.Write(buf, binary.BigEndian, imct); err != nil {
		return err
	}
	if err := binary.Write(buf, binary.BigEndian, uint16(0)); err != nil {
		return err
	}
	_, err := buf.Write(data)
	return err
}

func writeMCCRecord(buf *bytes.Buffer, index uint8, compIDs []uint16, reversible bool, decoIndex, offsetIndex uint8) error {
	if len(compIDs) == 0 {
		return fmt.Errorf("empty MCC component list")
	}
	compBytes := 1
	for _, id := range compIDs {
		if id > 255 {
			compBytes = 2
			break
		}
	}
	payload := &bytes.Buffer{}
	_ = binary.Write(payload, binary.BigEndian, uint16(0)) // Zmcc
	payload.WriteByte(index)                               // Imcc
	_ = binary.Write(payload, binary.BigEndian, uint16(0)) // Ymcc
	_ = binary.Write(payload, binary.BigEndian, uint16(1)) // Qmcc
	payload.WriteByte(1)                                   // Xmcci

	nmcci := uint16(len(compIDs))
	if compBytes == 2 {
		nmcci |= 0x8000
	}
	_ = binary.Write(payload, binary.BigEndian, nmcci)
	for _, id := range compIDs {
		if compBytes == 1 {
			payload.WriteByte(uint8(id))
		} else {
			_ = binary.Write(payload, binary.BigEndian, id)
		}
	}
	mmcci := uint16(len(compIDs))
	if compBytes == 2 {
		mmcci |= 0x8000
	}
	_ = binary.Write(payload, binary.BigEndian, mmcci)
	for _, id := range compIDs {
		if compBytes == 1 {
			payload.WriteByte(uint8(id))
		} else {
			_ = binary.Write(payload, binary.BigEndian, id)
		}
	}
	tmcc := uint32(decoIndex) | (uint32(offsetIndex) << 8)
	if reversible {
		tmcc |= 0x1 << 16
	}
	payload.WriteByte(byte((tmcc >> 16) & 0xFF))
	payload.WriteByte(byte((tmcc >> 8) & 0xFF))
	payload.WriteByte(byte(tmcc & 0xFF))

	if err := binary.Write(buf, binary.BigEndian, cs.MarkerMCC); err != nil {
		return err
	}
	if err := binary.Write(buf, binary.BigEndian, uint16(payload.Len()+2)); err != nil {
		return err
	}
	_, err := buf.Write(payload.Bytes())
	return err
}

func writeMCORecord(buf *bytes.Buffer, order []uint8) error {
	if len(order) == 0 {
		return nil
	}
	if len(order) > 255 {
		return fmt.Errorf("too many MCO stages: %d", len(order))
	}
	payload := &bytes.Buffer{}
	payload.WriteByte(uint8(len(order)))
	for _, id := range order {
		payload.WriteByte(id)
	}
	if err := binary.Write(buf, binary.BigEndian, cs.MarkerMCO); err != nil {
		return err
	}
	if err := binary.Write(buf, binary.BigEndian, uint16(payload.Len()+2)); err != nil {
		return err
	}
	_, err := buf.Write(payload.Bytes())
	return err
}

// ValidMCOOrder reports whether order is a permutation of the stage indices
// allowed by the MCC records.
func ValidMCOOrder(order []uint8, allowed []uint8) bool {
	if len(order) != len(allowed) {
		return false
	}
	allow := make(map[uint8]struct{}, len(allowed))
	for _, id := range allowed {
		allow[id] = struct{}{}
	}
	for _, id := range order {
		if _, ok := allow[id]; !ok {
			return false
		}
	}
	return true
}

// MCCIndicesForBindings returns the MCC stage index of each MCT binding.
func MCCIndicesForBindings(bindings []j2kparams.MCTBindingParams, components int) []uint8 {
	if len(bindings) == 0 {
		return nil
	}
	nextID := uint8(1)
	indices := make([]uint8, len(bindings))
	for i, b := range bindings {
		compIDs := b.ComponentIDs
		if len(compIDs) == 0 && components > 0 {
			compIDs = make([]uint16, components)
			for j := range compIDs {
				compIDs[j] = uint16(j)
			}
		}
		nextID++ // decorrelation index
		if b.Offsets != nil && len(b.Offsets) == len(compIDs) {
			nextID++ // offset index
		}
		indices[i] = nextID
		nextID++ // MCC index
	}
	return indices
}

// BindingOrderForMCO maps an MCO stage order to the order of the bindings it
// selects, appending any bindings the order omits.
func BindingOrderForMCO(bindings []j2kparams.MCTBindingParams, components int, order []uint8) []int {
	if len(bindings) == 0 || len(order) == 0 {
		return nil
	}
	nextID := uint8(1)
	mccIdx := make([]uint8, len(bindings))
	for i, b := range bindings {
		compIDs := b.ComponentIDs
		if len(compIDs) == 0 && components > 0 {
			compIDs = make([]uint16, components)
			for j := range compIDs {
				compIDs[j] = uint16(j)
			}
		}
		nextID++ // decorrelation index
		if b.Offsets != nil && len(b.Offsets) == len(compIDs) {
			nextID++ // offset index
		}
		mccIdx[i] = nextID
		nextID++ // MCC index
	}
	result := make([]int, 0, len(bindings))
	used := make([]bool, len(bindings))
	for _, id := range order {
		for i, idx := range mccIdx {
			if idx == id && !used[i] {
				result = append(result, i)
				used[i] = true
				break
			}
		}
	}
	for i := range bindings {
		if !used[i] {
			result = append(result, i)
		}
	}
	return result
}

// MCTElementSize returns the encoded byte size of one MCT matrix or offset
// element.
func MCTElementSize(et cs.MCTElementType) int {
	switch et {
	case cs.MCTElementInt16:
		return 2
	case cs.MCTElementInt32, cs.MCTElementFloat32:
		return 4
	case cs.MCTElementFloat64:
		return 8
	}
	return 0
}

// EstimateFixedOverhead builds the main header segments to estimate the
// constant bytes (excluding tile packet data).
func (h Header) EstimateFixedOverhead() int {
	buf := &bytes.Buffer{}
	// SOC
	if err := binary.Write(buf, binary.BigEndian, cs.MarkerSOC); err != nil {
		return buf.Len()
	}
	// SIZ, COD, QCD, RGN, COM
	if err := WriteSIZ(buf, h); err != nil {
		return buf.Len()
	}
	if err := WriteCOD(buf, h); err != nil {
		return buf.Len()
	}
	if err := WriteQCD(buf, h); err != nil {
		return buf.Len()
	}
	if err := WriteRGN(buf, h); err != nil {
		return buf.Len()
	}
	if err := WriteCOM(buf, h); err != nil {
		return buf.Len()
	}
	// Assume single tile overhead: SOT(12) + SOD(2) without data
	// We still include tile-part RGN if ROI present
	tile := &bytes.Buffer{}
	if err := binary.Write(tile, binary.BigEndian, cs.MarkerSOT); err != nil {
		return buf.Len()
	}
	_ = binary.Write(tile, binary.BigEndian, uint16(10))
	_ = binary.Write(tile, binary.BigEndian, uint16(0))
	_ = binary.Write(tile, binary.BigEndian, uint32(14))
	_ = binary.Write(tile, binary.BigEndian, uint8(0))
	_ = binary.Write(tile, binary.BigEndian, uint8(1))
	if err := WriteRGN(tile, h); err != nil {
		return buf.Len()
	}
	if err := binary.Write(tile, binary.BigEndian, cs.MarkerSOD); err != nil {
		return buf.Len()
	}
	// Append tile overhead
	buf.Write(tile.Bytes())
	// EOC
	if err := binary.Write(buf, binary.BigEndian, cs.MarkerEOC); err != nil {
		return buf.Len()
	}
	// Byte-stuffing applies to packet data; headers here are marker-coded, do not stuff
	return buf.Len()
}

// EstimateFixedOverheadForTiles estimates the constant bytes of a codestream
// carrying numTiles tiles.
func (h Header) EstimateFixedOverheadForTiles(numTiles int) int {
	if numTiles <= 1 {
		return h.EstimateFixedOverhead()
	}
	buf := &bytes.Buffer{}
	if err := binary.Write(buf, binary.BigEndian, cs.MarkerSOC); err != nil {
		return buf.Len()
	}
	if err := WriteSIZ(buf, h); err != nil {
		return buf.Len()
	}
	if err := WriteCOD(buf, h); err != nil {
		return buf.Len()
	}
	if err := WriteQCD(buf, h); err != nil {
		return buf.Len()
	}
	if err := WriteRGN(buf, h); err != nil {
		return buf.Len()
	}
	if err := WriteCOM(buf, h); err != nil {
		return buf.Len()
	}
	for tile := 0; tile < numTiles; tile++ {
		tileHeader := &bytes.Buffer{}
		if err := WriteRGN(tileHeader, h); err != nil {
			return buf.Len()
		}
		_ = binary.Write(buf, binary.BigEndian, cs.MarkerSOT)
		_ = binary.Write(buf, binary.BigEndian, uint16(10))
		_ = binary.Write(buf, binary.BigEndian, uint16(tile))
		_ = binary.Write(buf, binary.BigEndian, uint32(14+tileHeader.Len()))
		_ = binary.Write(buf, binary.BigEndian, uint8(0))
		_ = binary.Write(buf, binary.BigEndian, uint8(1))
		buf.Write(tileHeader.Bytes())
		if err := binary.Write(buf, binary.BigEndian, cs.MarkerSOD); err != nil {
			return buf.Len()
		}
	}
	if err := binary.Write(buf, binary.BigEndian, cs.MarkerEOC); err != nil {
		return buf.Len()
	}
	return buf.Len()
}

// log2 returns floor(log2(n)) for positive n.
func log2(n int) int {
	if n <= 0 {
		return 0
	}
	shift := 0
	for n > 1 {
		n >>= 1
		shift++
	}
	return shift
}
