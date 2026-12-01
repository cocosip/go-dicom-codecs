package baseline

import (
	"github.com/cocosip/go-dicom/pkg/imaging/codec"
)

// Ensure JPEGBaselineParameters implements codec.Parameters
var _ codec.Parameters = (*JPEGBaselineParameters)(nil)

// JPEGBaselineParameters contains parameters for JPEG Baseline compression
type JPEGBaselineParameters struct {
	// Quality controls the JPEG compression quality (1-100)
	// - 100: Best quality, minimal compression
	// - 90:  High quality (default)
	// - 75:  Medium quality, good balance
	// - 50:  Lower quality, higher compression
	// - 1:   Lowest quality, maximum compression
	Quality int

	// OptimizeHuffmanTables builds image-specific Huffman tables. It shrinks the
	// stream but costs an extra statistics pass; the reference encoder uses the
	// standard IJG tables, so benchmarks set this to false to align settings.
	OptimizeHuffmanTables bool

	// internal storage for compatibility with generic parameter interface
	params map[string]interface{}
}

// NewBaselineParameters creates a new JPEGBaselineParameters with default values
func NewBaselineParameters() *JPEGBaselineParameters {
	return &JPEGBaselineParameters{
		Quality:               90, // Default high quality
		OptimizeHuffmanTables: true,
		params:                make(map[string]interface{}),
	}
}

// Clone returns an independent copy of the parameters.
func (p *JPEGBaselineParameters) Clone() codec.Parameters {
	if p == nil {
		return (*JPEGBaselineParameters)(nil)
	}
	clone := *p
	clone.params = make(map[string]interface{}, len(p.params))
	for key, value := range p.params {
		clone.params[key] = value
	}
	return &clone
}

// GetParameter retrieves a parameter by name (implements codec.Parameters)
func (p *JPEGBaselineParameters) GetParameter(name string) interface{} {
	switch name {
	case "quality":
		return p.Quality
	case "optimizeHuffmanTables":
		return p.OptimizeHuffmanTables
	default:
		// Check custom parameters
		return p.params[name]
	}
}

// SetParameter sets a parameter value (implements codec.Parameters)
func (p *JPEGBaselineParameters) SetParameter(name string, value interface{}) {
	switch name {
	case "quality":
		if v, ok := value.(int); ok {
			p.Quality = v
		}
	case "optimizeHuffmanTables":
		if v, ok := value.(bool); ok {
			p.OptimizeHuffmanTables = v
		}
	default:
		// Store as custom parameter
		p.params[name] = value
	}
}

// Validate checks if the parameters are valid
func (p *JPEGBaselineParameters) Validate() error {
	if p.Quality < 1 || p.Quality > 100 {
		p.Quality = 90 // Reset to default
	}
	return nil
}

// WithQuality sets the quality and returns the parameters for chaining
func (p *JPEGBaselineParameters) WithQuality(quality int) *JPEGBaselineParameters {
	p.Quality = quality
	return p
}

// WithOptimizeHuffmanTables enables or disables image-specific Huffman tables.
func (p *JPEGBaselineParameters) WithOptimizeHuffmanTables(optimize bool) *JPEGBaselineParameters {
	p.OptimizeHuffmanTables = optimize
	return p
}
