package jpeg2000

import (
	"github.com/cocosip/go-dicom-codecs/jpeg2000/internal/common/codestream"
	"github.com/cocosip/go-dicom-codecs/jpeg2000/internal/classic"
)

// Decoder decodes classic JPEG 2000 codestreams with the reference engine.
type Decoder = classic.Decoder

// NewDecoder creates a classic JPEG 2000 decoder.
func NewDecoder() *Decoder {
	return classic.NewDecoder()
}

// TileLayout describes the tile geometry derived from a SIZ segment.
type TileLayout = classic.TileLayout

// TileAssembler reconstructs image samples from decoded tiles.
type TileAssembler = classic.TileAssembler

// NewTileLayout creates a tile layout from a SIZ segment.
func NewTileLayout(siz *codestream.SIZSegment) *TileLayout {
	return classic.NewTileLayout(siz)
}

// NewTileAssembler creates a tile assembler from a SIZ segment.
func NewTileAssembler(siz *codestream.SIZSegment) *TileAssembler {
	return classic.NewTileAssembler(siz)
}
