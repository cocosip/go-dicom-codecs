package extended

// Options controls optional JPEG Extended encoder behavior.
type Options struct {
	// OptimizeHuffmanTables builds image-specific Huffman tables, which shrink
	// the stream at the cost of an extra statistics pass. The reference
	// encoder uses the standard tables, so benchmarks align on false.
	OptimizeHuffmanTables bool
}

// Encode encodes pixel data to JPEG Extended format (SOF1)
// components: 1 for grayscale, 3 for RGB
// bitDepth: 8 or 12 bits per sample
// quality: 1-100, where 100 is best quality
func Encode(pixelData []byte, width, height, components, bitDepth, quality int) ([]byte, error) {
	return EncodeWithOptions(pixelData, width, height, components, bitDepth, quality, Options{OptimizeHuffmanTables: true})
}

// EncodeWithOptions encodes pixel data with explicit options.
func EncodeWithOptions(pixelData []byte, width, height, components, bitDepth, quality int, opts Options) ([]byte, error) {
	if bitDepth == sequential12Precision {
		return encodeSequential12(pixelData, width, height, components, quality, opts)
	}

	return encodeSimple(pixelData, width, height, components, bitDepth, quality, opts)
}
