package block

import "fmt"

// Encoder implements the HTJ2K High-Throughput block encoder
// Reference: ITU-T T.814 | ISO/IEC 15444-15:2019
//
// HTJ2K replaces the standard EBCOT Tier-1 encoder with a high-throughput
// block coder that processes samples in 2x2 quads using three entropy coding tools:
// 1. MagSgn - Magnitude and sign bits
// 2. MEL - Adaptive run-length coding for quad significance
// 3. VLC - Variable-length coding for sample patterns with context and U-VLC
// Encoder encodes HTJ2K blocks using MagSgn, MEL, VLC and UVLC segments.
type Encoder struct {
	// Block dimensions
	width  int
	height int

	// Input data
	data []int32 // Wavelet coefficients

	// Encoding state
	roishift     int
	kmax         int
	irreversible bool

	// Scratch owned by this encoder and reused by every block it codes.
	words []uint32
	mel   *melWriter
	vlc   *vlcWriter
	ms    *msWriter
	eVal  []uint8
	cxVal []uint8
}

// Reset re-targets the encoder at a block of the given size and drops the
// per-block coding parameters; the scratch buffers stay for the next block.
func (h *Encoder) Reset(width, height int) {
	h.width = width
	h.height = height
	h.data = nil
	h.roishift = 0
	h.kmax = 0
	h.irreversible = false
}

// NewEncoder creates a new HT block encoder
func NewEncoder(width, height int) *Encoder {
	enc := &Encoder{
		width:  width,
		height: height,
	}

	return enc
}

// SetKMax accepts the JPEG 2000 band Kmax value when supplied by the outer
// encoder. HT engine derives HT cleanup precision from this value.
func (h *Encoder) SetKMax(kmax int) {
	h.kmax = kmax
}

// SetIrreversible selects the HT engine's irreversible code-block transfer, whose
// input coefficients are already quantized into the 32-bit magnitude domain.
func (h *Encoder) SetIrreversible(irreversible bool) {
	h.irreversible = irreversible
}

// Encode encodes a code-block using HTJ2K HT cleanup pass
// Reference: ITU-T T.814 | ISO/IEC 15444-15:2019
func (h *Encoder) Encode(data []int32, _ int, roishift int) ([]byte, error) {
	if len(data) != h.width*h.height {
		return nil, fmt.Errorf("data size mismatch: expected %d, got %d",
			h.width*h.height, len(data))
	}

	h.data = data
	h.roishift = roishift

	if h.kmax <= 0 {
		return nil, fmt.Errorf("HTJ2K HT engine cleanup encoding requires Kmax coding context")
	}
	return h.encodeCleanup(data)
}

func writeScupLocator(block []byte, scup int) {
	if len(block) < 2 {
		return
	}
	block[len(block)-1] = byte(scup >> 4)
	block[len(block)-2] = (block[len(block)-2] & 0xF0) | byte(scup&0x0F)
}
