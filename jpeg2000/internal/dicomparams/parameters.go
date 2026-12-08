// Package dicomparams holds the single parameter model shared by the JPEG 2000
// lossless, JPEG 2000 lossy and HTJ2K DICOM codec adapters.
//
// One generic [Parameters] type carries the adapter mode: the progression-order
// type is a type parameter so each adapter keeps its exact public field type,
// and the mode marker selects the adapter's parameter contract in
// [Parameters.Clone], [Parameters.GetParameter], [Parameters.SetParameter] and
// [Parameters.Validate].
package dicomparams

import (
	"fmt"

	j2kparams "github.com/cocosip/go-dicom-codecs/jpeg2000/internal/params"
	"github.com/cocosip/go-dicom/pkg/dicom/codec"
)

const (
	paramTargetRatio      = "targetRatio"
	paramProgressionOrder = "progressionOrder"
)

// Mode identifies the parameter contract of an adapter.
type Mode uint8

const (
	// Lossless is the JPEG 2000 Lossless (.90/.92) parameter contract.
	Lossless Mode = iota
	// Lossy is the JPEG 2000 Lossy (.91/.93) parameter contract.
	Lossy
	// HTJ2K is the HTJ2K (.201/.202/.203) parameter contract.
	HTJ2K
)

type modeCarrier interface{ mode() Mode }

// LosslessMode selects the JPEG 2000 Lossless parameter contract.
type LosslessMode struct{}

func (LosslessMode) mode() Mode { return Lossless }

// LossyMode selects the JPEG 2000 Lossy parameter contract.
type LossyMode struct{}

func (LossyMode) mode() Mode { return Lossy }

// HTJ2KMode selects the HTJ2K parameter contract.
type HTJ2KMode struct{}

func (HTJ2KMode) mode() Mode { return HTJ2K }

// orderType is the set of progression-order field types used by the adapters.
type orderType interface{ ~int | ~uint8 }

// modeOf returns the mode selected by the marker type M.
func modeOf[M modeCarrier]() Mode {
	var zero M
	return zero.mode()
}

// Parameters is the shared parameter set.
//
// O is the progression-order field type used by the adapter. M selects the
// adapter's parameter contract.
type Parameters[O orderType, M modeCarrier] struct {
	// NumLevels controls the number of wavelet decomposition levels (0-6)
	// - 0: No decomposition (minimal compression, fastest)
	// - 1: Single-level decomposition
	// - 3: Medium levels (good balance)
	// - 5: Default, recommended for most images
	// - 6: Maximum levels (best compression for large images)
	//
	// More levels generally provide better compression but require more computation.
	// For small images (< 128x128), use fewer levels (1-3).
	// For large images (>= 512x512), use more levels (5-6).
	NumLevels int

	// AllowMCT controls whether a multi-component transform (RCT/ICT or custom MCT) is applied.
	// reference enables MCT for RGB only when AllowMCT is true.
	AllowMCT bool

	// Rate is the fo-dicom/reference style target rate parameter.
	// Effective target ratio ~= Rate * BitsStored / BitsAllocated.
	Rate int

	// RateLevels is the fo-dicom/reference layer ladder used with Rate.
	// Default: [1280, 640, 320, 160, 80, 40, 20, 10, 5].
	RateLevels []int

	// ProgressionOrder mirrors the JPEG 2000 progression order
	// (0=LRCP,1=RLCP,2=RPCL,3=PCRL,4=CPRL).
	ProgressionOrder O

	// NumLayers controls the number of quality layers.
	NumLayers int

	// TargetRatio requests a target compression ratio; used by PCRD when >0.
	TargetRatio float64

	// UsePCRDOpt toggles PCRD-style layer allocation when layering/TargetRatio is requested.
	UsePCRDOpt bool

	// AppendLosslessLayer adds a final lossless layer (rate=0) after target-rate layers,
	// mirroring reference behavior when Rate>0 in lossless syntax. Default: false.
	AppendLosslessLayer bool

	// Comment overrides the COM marker text written in the main header.
	Comment string

	// Irreversible controls wavelet type:
	// true = irreversible 9/7 (lossy), false = reversible 5/3.
	Irreversible bool

	// IsVerbose enables verbose logging in wrappers that support it.
	IsVerbose bool

	// UpdatePhotometricInterpretation is kept for fo-dicom parameter compatibility.
	UpdatePhotometricInterpretation bool

	// EncodeSignedPixelValuesAsUnsigned is kept for fo-dicom parameter compatibility.
	EncodeSignedPixelValuesAsUnsigned bool

	// QuantStepScale scales the quantization step derived from rate ratio (>1 = more compression).
	// Default: 1.0 (no scaling).
	QuantStepScale float64

	// SubbandSteps allows explicit per-subbands quantization steps (lossy).
	// Length must be 3*NumLevels+1 when set.
	SubbandSteps []float64

	// Quality controls lossy compression quality (1-100). Only applies to lossy
	// encoding. For lossless, this parameter is ignored.
	Quality int

	// BlockWidth specifies the code-block width. Valid range: 4-1024 (power of 2).
	BlockWidth int

	// BlockHeight specifies the code-block height. Valid range: 4-1024 (power of 2).
	BlockHeight int

	// params stores parameters that are not part of the adapter's typed contract.
	params map[string]interface{}
}

// Clone returns an independent copy of the parameters.
func (p *Parameters[O, M]) Clone() codec.Parameters {
	if p == nil {
		return (*Parameters[O, M])(nil)
	}
	clone := *p
	clone.RateLevels = append([]int(nil), p.RateLevels...)
	clone.SubbandSteps = append([]float64(nil), p.SubbandSteps...)
	clone.params = make(map[string]interface{}, len(p.params))
	for key, value := range p.params {
		clone.params[key] = value
	}
	return &clone
}

// ParameterTypeName returns the parameter type name used in invalid-parameter
// errors. The adapter names are kept stable even though the three public types
// are now aliases of the shared type.
func ParameterTypeName(parameters codec.Parameters) string {
	if named, ok := parameters.(interface{ legacyTypeName() string }); ok {
		return named.legacyTypeName()
	}
	return fmt.Sprintf("%T", parameters)
}

func (p *Parameters[O, M]) legacyTypeName() string {
	switch modeOf[M]() {
	case Lossless:
		return "*lossless.JPEG2000LosslessParameters"
	case Lossy:
		return "*lossy.JPEG2000LossyParameters"
	default:
		return "*htj2k.Parameters"
	}
}

// GetParameter retrieves a parameter by name (implements codec.Parameters).
func (p *Parameters[O, M]) GetParameter(name string) interface{} {
	if v, ok := p.getSharedParameter(name); ok {
		return v
	}
	var (
		v  interface{}
		ok bool
	)
	switch modeOf[M]() {
	case Lossless:
		v, ok = p.getLosslessParameter(name)
	case Lossy:
		v, ok = p.getLossyParameter(name)
	case HTJ2K:
		v, ok = p.getHTJ2KParameter(name)
	}
	if ok {
		return v
	}
	return p.params[name]
}

// getSharedParameter resolves the parameter names every adapter contract
// carries, plus the names shared by the two classic JPEG 2000 contracts.
func (p *Parameters[O, M]) getSharedParameter(name string) (interface{}, bool) {
	switch name {
	case "numLevels":
		return p.NumLevels, true
	case "comment":
		return p.Comment, true
	}
	if modeOf[M]() == HTJ2K {
		return nil, false
	}
	switch name {
	case "rate":
		return p.Rate, true
	case "rateLevels":
		return p.RateLevels, true
	case "allowMCT":
		return p.AllowMCT, true
	case "numLayers":
		return p.NumLayers, true
	case paramTargetRatio:
		return p.TargetRatio, true
	}
	return nil, false
}

func (p *Parameters[O, M]) getLosslessParameter(name string) (interface{}, bool) {
	switch name {
	case paramProgressionOrder:
		return p.ProgressionOrder, true
	case "usePCRDOpt":
		return p.UsePCRDOpt, true
	case "appendLosslessLayer":
		return p.AppendLosslessLayer, true
	}
	return nil, false
}

func (p *Parameters[O, M]) getLossyParameter(name string) (interface{}, bool) {
	switch name {
	case "irreversible":
		return p.Irreversible, true
	case "isVerbose":
		return p.IsVerbose, true
	case "updatePhotometricInterpretation":
		return p.UpdatePhotometricInterpretation, true
	case "encodeSignedPixelValuesAsUnsigned":
		return p.EncodeSignedPixelValuesAsUnsigned, true
	case "quantStepScale":
		return p.QuantStepScale, true
	case "subbandSteps":
		return p.SubbandSteps, true
	}
	return nil, false
}

func (p *Parameters[O, M]) getHTJ2KParameter(name string) (interface{}, bool) {
	switch name {
	case paramProgressionOrder:
		return p.ProgressionOrder, true
	case "quality":
		return p.Quality, true
	case "blockWidth":
		return p.BlockWidth, true
	case "blockHeight":
		return p.BlockHeight, true
	}
	return nil, false
}

// SetParameter sets a parameter value (implements codec.Parameters).
func (p *Parameters[O, M]) SetParameter(name string, value interface{}) {
	if p.setSharedParameter(name, value) {
		return
	}
	var handled bool
	switch modeOf[M]() {
	case Lossless:
		handled = p.setLosslessParameter(name, value)
	case Lossy:
		handled = p.setLossyParameter(name, value)
	case HTJ2K:
		handled = p.setHTJ2KParameter(name, value)
	}
	if handled {
		return
	}
	if p.params == nil {
		p.params = make(map[string]interface{})
	}
	p.params[name] = value
}

func (p *Parameters[O, M]) setSharedParameter(name string, value interface{}) bool {
	switch name {
	case "numLevels":
		if v, ok := value.(int); ok {
			p.NumLevels = v
		}
		return true
	case "comment":
		if v, ok := value.(string); ok {
			p.Comment = v
		}
		return true
	}
	if modeOf[M]() == HTJ2K {
		return false
	}
	switch name {
	case "rate":
		if v, ok := value.(int); ok {
			p.Rate = v
		}
		return true
	case "rateLevels":
		if v, ok := value.([]int); ok {
			p.RateLevels = v
		}
		return true
	case "allowMCT":
		if v, ok := value.(bool); ok {
			p.AllowMCT = v
		}
		return true
	case "numLayers":
		if v, ok := value.(int); ok {
			p.NumLayers = v
		}
		return true
	}
	return false
}

func (p *Parameters[O, M]) setLosslessParameter(name string, value interface{}) bool {
	switch name {
	case paramTargetRatio:
		switch v := value.(type) {
		case float64:
			p.TargetRatio = v
		case float32:
			p.TargetRatio = float64(v)
		case int:
			p.TargetRatio = float64(v)
		}
		return true
	case paramProgressionOrder:
		switch v := value.(type) {
		case O:
			p.ProgressionOrder = v
		case int:
			if v >= 0 {
				p.ProgressionOrder = O(v)
			}
		}
		return true
	case "usePCRDOpt":
		if v, ok := value.(bool); ok {
			p.UsePCRDOpt = v
		}
		return true
	case "appendLosslessLayer":
		if v, ok := value.(bool); ok {
			p.AppendLosslessLayer = v
		}
		return true
	}
	return false
}

func (p *Parameters[O, M]) setLossyParameter(name string, value interface{}) bool {
	switch name {
	case paramTargetRatio:
		if v, ok := value.(float64); ok {
			p.TargetRatio = v
		}
		return true
	case "irreversible":
		if v, ok := value.(bool); ok {
			p.Irreversible = v
		}
		return true
	case "isVerbose":
		if v, ok := value.(bool); ok {
			p.IsVerbose = v
		}
		return true
	case "updatePhotometricInterpretation":
		if v, ok := value.(bool); ok {
			p.UpdatePhotometricInterpretation = v
		}
		return true
	case "encodeSignedPixelValuesAsUnsigned":
		if v, ok := value.(bool); ok {
			p.EncodeSignedPixelValuesAsUnsigned = v
		}
		return true
	case "quantStepScale":
		switch v := value.(type) {
		case float64:
			p.QuantStepScale = v
		case float32:
			p.QuantStepScale = float64(v)
		}
		return true
	case "subbandSteps":
		if v, ok := value.([]float64); ok {
			p.SubbandSteps = v
		}
		return true
	}
	return false
}

func (p *Parameters[O, M]) setHTJ2KParameter(name string, value interface{}) bool {
	switch name {
	case paramProgressionOrder:
		switch v := value.(type) {
		case O:
			p.ProgressionOrder = v
		case int:
			p.ProgressionOrder = O(v)
		}
		return true
	case "quality":
		if v, ok := value.(int); ok {
			p.Quality = v
		}
		return true
	case "blockWidth":
		if v, ok := value.(int); ok {
			p.BlockWidth = v
		}
		return true
	case "blockHeight":
		if v, ok := value.(int); ok {
			p.BlockHeight = v
		}
		return true
	}
	return false
}

// Validate checks if the parameters are valid and adjusts them if needed.
func (p *Parameters[O, M]) Validate() error {
	switch modeOf[M]() {
	case Lossless:
		if p.NumLevels < 0 || p.NumLevels > 6 {
			p.NumLevels = 5
		}
		if p.NumLayers < 1 {
			p.NumLayers = 1
		}
		if p.Rate < 0 {
			p.Rate = 0
		}
		if p.Rate > 0 && len(p.RateLevels) == 0 {
			p.RateLevels = DefaultRateLevels()
		}
		if p.ProgressionOrder > 4 {
			p.ProgressionOrder = 0
		}
		if p.TargetRatio < 0 {
			p.TargetRatio = 0
		}
		if p.AppendLosslessLayer && p.NumLayers < 2 && p.TargetRatio > 0 {
			// Ensure at least two layers when requesting a final lossless layer with a target ratio
			p.NumLayers = 2
		}
	case Lossy:
		if p.Rate <= 0 {
			p.Rate = 16
		}
		if len(p.RateLevels) == 0 {
			p.RateLevels = DefaultRateLevels()
		}
		if p.NumLevels < 0 || p.NumLevels > 6 {
			p.NumLevels = 5
		}
		if p.NumLayers < 1 {
			p.NumLayers = 1
		}
		if p.QuantStepScale <= 0 {
			p.QuantStepScale = 1.0
		}
	case HTJ2K:
		if p.Quality < 1 {
			p.Quality = 1
		} else if p.Quality > 100 {
			p.Quality = 100
		}
		p.BlockWidth = normalizeBlockSize(p.BlockWidth)
		p.BlockHeight = normalizeBlockSize(p.BlockHeight)
		if p.NumLevels < 0 {
			p.NumLevels = 0
		} else if p.NumLevels > 6 {
			p.NumLevels = 6
		}
		// HTJ2K.ProgressionRPCL is 2; the shared package cannot import the adapter.
		if p.ProgressionOrder < 0 || p.ProgressionOrder > 4 {
			p.ProgressionOrder = 2
		}
	}
	return nil
}

// normalizeBlockSize clamps a code-block dimension to 4-1024 and rounds it to
// the nearest power of 2.
func normalizeBlockSize(size int) int {
	if size < 4 {
		size = 4
	} else if size > 1024 {
		size = 1024
	}
	return NearestPowerOf2(size)
}

// WithNumLevels sets the number of decomposition levels and returns the parameters for chaining.
func (p *Parameters[O, M]) WithNumLevels(numLevels int) *Parameters[O, M] {
	p.NumLevels = numLevels
	return p
}

// WithAllowMCT toggles default MCT (RCT/ICT or custom matrix application).
func (p *Parameters[O, M]) WithAllowMCT(allow bool) *Parameters[O, M] {
	p.AllowMCT = allow
	return p
}

// WithRate sets fo-dicom/reference style rate and returns the parameters for chaining.
func (p *Parameters[O, M]) WithRate(rate int) *Parameters[O, M] {
	p.Rate = rate
	return p
}

// WithRateLevels sets fo-dicom/reference style rate levels and returns the parameters for chaining.
func (p *Parameters[O, M]) WithRateLevels(levels []int) *Parameters[O, M] {
	p.RateLevels = levels
	return p
}

// WithProgression sets the progression order (0-4).
func (p *Parameters[O, M]) WithProgression(order O) *Parameters[O, M] {
	p.ProgressionOrder = order
	return p
}

// WithProgressionOrder sets the HTJ2K .202 packet progression order.
func (p *Parameters[O, M]) WithProgressionOrder(order O) *Parameters[O, M] {
	p.ProgressionOrder = order
	return p
}

// WithNumLayers sets number of quality layers.
func (p *Parameters[O, M]) WithNumLayers(layers int) *Parameters[O, M] {
	p.NumLayers = layers
	return p
}

// WithTargetRatio sets target compression ratio.
func (p *Parameters[O, M]) WithTargetRatio(ratio float64) *Parameters[O, M] {
	p.TargetRatio = ratio
	return p
}

// WithPCRD enables PCRD optimization flag.
func (p *Parameters[O, M]) WithPCRD(enable bool) *Parameters[O, M] {
	p.UsePCRDOpt = enable
	return p
}

// WithAppendLosslessLayer toggles adding a final lossless layer (rate=0).
func (p *Parameters[O, M]) WithAppendLosslessLayer(enable bool) *Parameters[O, M] {
	p.AppendLosslessLayer = enable
	return p
}

// WithIrreversible sets wavelet mode and returns the parameters for chaining.
func (p *Parameters[O, M]) WithIrreversible(irreversible bool) *Parameters[O, M] {
	p.Irreversible = irreversible
	return p
}

// WithQuantStepScale sets the global quantization step scale (>1 increases compression).
func (p *Parameters[O, M]) WithQuantStepScale(scale float64) *Parameters[O, M] {
	p.QuantStepScale = scale
	return p
}

// WithSubbandSteps sets explicit per-subbands quantization steps.
func (p *Parameters[O, M]) WithSubbandSteps(steps []float64) *Parameters[O, M] {
	p.SubbandSteps = steps
	return p
}

// WithQuality sets the lossy quality and returns the parameters for chaining.
func (p *Parameters[O, M]) WithQuality(quality int) *Parameters[O, M] {
	p.Quality = quality
	return p
}

// WithBlockSize sets both block width and height and returns the parameters for chaining.
func (p *Parameters[O, M]) WithBlockSize(width, height int) *Parameters[O, M] {
	p.BlockWidth = width
	p.BlockHeight = height
	return p
}

// WithComment overrides the COM marker text.
func (p *Parameters[O, M]) WithComment(comment string) *Parameters[O, M] {
	p.Comment = comment
	return p
}

// WithMCTBindings sets multi-component transform bindings.
func (p *Parameters[O, M]) WithMCTBindings(bindings []j2kparams.MCTBindingParams) *Parameters[O, M] {
	p.SetParameter("mctBindings", bindings)
	return p
}

// DefaultRateLevels returns a fresh copy of the default fo-dicom/reference
// layer ladder.
func DefaultRateLevels() []int {
	return []int{1280, 640, 320, 160, 80, 40, 20, 10, 5}
}

// LayersFromRateLevels returns the number of quality layers implied by the
// rate ladder.
func LayersFromRateLevels(rate int, levels []int) int {
	if rate <= 0 || len(levels) == 0 {
		return 1
	}
	layers := 1
	for _, v := range levels {
		if v > rate {
			layers++
		}
	}
	if layers < 1 {
		return 1
	}
	return layers
}

// LayerRates returns the layer rates implied by the rate ladder. When
// appendLossless is true a final lossless layer (rate 0) is appended.
func LayerRates(rate int, levels []int, bitsStored, bitsAllocated int, appendLossless bool) []float64 {
	if rate <= 0 {
		return nil
	}
	rates := make([]float64, 0, len(levels)+2)
	for _, v := range levels {
		if v > rate {
			rates = append(rates, float64(v))
			continue
		}
		break
	}
	if bitsAllocated <= 0 {
		bitsAllocated = bitsStored
	}
	if bitsStored <= 0 || bitsAllocated <= 0 {
		rates = append(rates, float64(rate))
	} else {
		rates = append(rates, float64(rate)*float64(bitsStored)/float64(bitsAllocated))
	}
	if appendLossless {
		rates = append(rates, 0)
	}
	return rates
}

// NearestPowerOf2 returns the nearest power of 2 to the given value.
func NearestPowerOf2(n int) int {
	if n <= 0 {
		return 1
	}

	// Find the highest bit set
	power := 1
	for power < n {
		power <<= 1
	}

	// Check if previous power of 2 is closer
	prevPower := power >> 1
	if n-prevPower < power-n {
		return prevPower
	}
	return power
}
