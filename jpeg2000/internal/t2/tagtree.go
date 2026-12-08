package t2

import (
	"fmt"
)

// TagTree represents a hierarchical data structure for encoding/decoding
// inclusion and zero bitplane information in JPEG 2000 packet headers.
// Implementation follows ISO/IEC 15444-1 Section B.10.2 and the reference's tgt.c
//
// Every level's node state lives in one backing slice: the per-level widths and
// offsets are stored in front of the nodes, so a tree costs at most two
// allocations however many levels it has and can be re-initialised in place.
type TagTree struct {
	width  int // Width of the leaf level (number of code-blocks)
	height int // Height of the leaf level
	levels int // Number of levels in the tree

	// data holds [level widths][level offsets][nodes][low][known]. The views
	// below all point into it.
	data  []int
	nodes []int // Node values at each level (matches the reference's tgt_node_t)
	low   []int // Lower bound known so far
	known []int // 1 once the exact value has been written
}

// NewTagTree creates a new tag tree with the given leaf dimensions.
func NewTagTree(width, height int) *TagTree {
	tt := &TagTree{}
	tt.init(width, height)
	return tt
}

// init lays out the levels for the given leaf dimensions and resets every node,
// reusing the backing array of a previously used tree when it is large enough.
func (tt *TagTree) init(width, height int) {
	if width <= 0 || height <= 0 {
		width, height = 1, 1
	}
	tt.width, tt.height = width, height

	// Each level reduces the dimensions by half (rounded up). Level 0 is the
	// leaf level, the last level is the 1x1 root.
	levels, nodeCount := 1, 0
	for w, h := width, height; ; {
		nodeCount += w * h
		if w == 1 && h == 1 {
			break
		}
		w = (w + 1) / 2
		h = (h + 1) / 2
		levels++
	}
	tt.levels = levels

	need := 2*levels + 3*nodeCount
	if cap(tt.data) < need {
		tt.data = make([]int, need)
	}
	tt.data = tt.data[:need]
	base := 2 * levels
	tt.nodes = tt.data[base : base+nodeCount]
	tt.low = tt.data[base+nodeCount : base+2*nodeCount]
	tt.known = tt.data[base+2*nodeCount : base+3*nodeCount]

	// Pre-calculate the width and the node offset of every level.
	offset := 0
	w, h := width, height
	for level := 0; level < levels; level++ {
		tt.data[level] = w
		tt.data[levels+level] = offset
		offset += w * h
		w = (w + 1) / 2
		h = (h + 1) / 2
	}

	tt.reset()
}

// BitReader interface for reading bits from packet header
type BitReader interface {
	ReadBit() (int, error)
}

// BitWriter interface for writing bits to packet header
type BitWriter interface {
	WriteBit(bit int) error
}

// Decode decodes the tag tree value for the specified leaf position (x, y)
// up to the threshold value. Returns the decoded value.
// Implementation follows the reference's tgt_decode().
func (tt *TagTree) Decode(br BitReader, x, y, threshold int) (int, error) {
	if x < 0 || x >= tt.width || y < 0 || y >= tt.height {
		return 0, fmt.Errorf("tag tree position out of bounds: (%d,%d) not in [0,%d)x[0,%d)",
			x, y, tt.width, tt.height)
	}

	type nodePos struct{ level, idx int }
	var stackBuf [16]nodePos
	stack := stackBuf[:0]
	if tt.levels > len(stackBuf) {
		stack = make([]nodePos, 0, tt.levels)
	}

	px, py := x, y
	for level := 0; level < tt.levels; level++ {
		stack = append(stack, nodePos{level: level, idx: py*tt.data[level] + px})
		if level < tt.levels-1 {
			px /= 2
			py /= 2
		}
	}

	low := 0
	for i := len(stack) - 1; i >= 0; i-- {
		node := stack[i]
		off := tt.data[tt.levels+node.level] + node.idx

		if low > tt.low[off] {
			tt.low[off] = low
		} else {
			low = tt.low[off]
		}

		for low < threshold && low < tt.nodes[off] {
			bit, err := br.ReadBit()
			if err != nil {
				return tt.nodes[off], err
			}
			if bit != 0 {
				tt.nodes[off] = low
			} else {
				low++
			}
		}

		tt.low[off] = low
	}

	leaf := stack[0]
	return tt.nodes[tt.data[tt.levels+leaf.level]+leaf.idx], nil
}

// Width returns the width of the tag tree (number of code-blocks in x direction)
func (tt *TagTree) Width() int {
	return tt.width
}

// Height returns the height of the tag tree (number of code-blocks in y direction)
func (tt *TagTree) Height() int {
	return tt.height
}

// GetNumLevels returns the number of levels in the tag tree
func (tt *TagTree) GetNumLevels() int {
	return tt.levels
}

// GetValue returns the current value at position (x, y)
// For encoding, returns the node value set by SetValue
// For decoding, returns the decoded state value
func (tt *TagTree) GetValue(x, y int) int {
	if x < 0 || x >= tt.width || y < 0 || y >= tt.height {
		return 0
	}

	idx := y*tt.width + x
	if idx >= len(tt.nodes) {
		return 0
	}

	// Return node value (used for both encoding and decoding after decode completes)
	// During decoding, states will be copied to nodes by the decoder
	return tt.nodes[idx]
}

// SetValue sets the value at position (x, y) and propagates to parent nodes
// This matches the reference's tgt_setvalue
func (tt *TagTree) SetValue(x, y, value int) {
	if x < 0 || x >= tt.width || y < 0 || y >= tt.height {
		return
	}

	// Set value at leaf level and propagate upward
	px, py := x, y

	for level := 0; level < tt.levels; level++ {
		off := tt.data[tt.levels+level]
		end := len(tt.nodes)
		if level+1 < tt.levels {
			end = tt.data[tt.levels+level+1]
		}
		idx := py*tt.data[level] + px
		if idx >= end-off {
			break
		}

		// Only update if new value is smaller (minimum propagation)
		if tt.nodes[off+idx] > value {
			tt.nodes[off+idx] = value
		} else {
			// Parent already has smaller or equal value, stop propagation
			break
		}

		// Move to parent level
		if level+1 < tt.levels {
			px = px / 2
			py = py / 2
		}
	}
}

// SetLeaf stores a leaf value without touching the parents. Paired with
// RebuildAliasedParents it reproduces the reference's parent computation,
// which reads the four children through a flat ceil-width stride and therefore
// aliases across rows when a level has an odd width.
func (tt *TagTree) SetLeaf(x, y, value int) {
	if x < 0 || x >= tt.width || y < 0 || y >= tt.height {
		return
	}
	off := tt.data[tt.levels]
	idx := y*tt.width + x
	if off+idx < len(tt.nodes) && value < tt.nodes[off+idx] {
		tt.nodes[off+idx] = value
	}
}

// RebuildAliasedParents recomputes every level above the leaves from the level
// below, reading children with the reference's flat stride.
func (tt *TagTree) RebuildAliasedParents() {
	for l := 1; l < tt.levels; l++ {
		w := tt.data[l]
		base := tt.data[tt.levels+l]
		pbase := tt.data[tt.levels+l-1]
		pw := tt.data[l-1]
		next := len(tt.nodes)
		if l+1 < tt.levels {
			next = tt.data[tt.levels+l+1]
		}
		h := (next - base) / w
		ph := (base - pbase) / pw
		pcount := pw * ph
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				best := 999
				for dy := 0; dy < 2; dy++ {
					for dx := 0; dx < 2; dx++ {
						idx := (2*x + dx) + (2*y+dy)*pw
						if idx >= 0 && idx < pcount && tt.nodes[pbase+idx] < best {
							best = tt.nodes[pbase+idx]
						}
					}
				}
				tt.nodes[base+y*w+x] = best
			}
		}
	}
}

// Reset resets all node states and values (for decoding a new packet or resetting the tree)
// Matches the reference's tgt_reset behavior
func (tt *TagTree) Reset() {
	tt.reset()
}

// ResetEncoding resets encoding state (low and known) for a new packet
// This matches the reference's tgt_reset
func (tt *TagTree) ResetEncoding() {
	tt.reset()
}

// reset puts every node back to its initial state: value 999 (matches
// the reference's tgt_reset), low bound 0 and "not yet known".
func (tt *TagTree) reset() {
	for i := range tt.nodes {
		tt.nodes[i] = 999
		tt.low[i] = 0
		tt.known[i] = 0
	}
}

// Encode encodes the tag tree value for the specified leaf position (x, y)
// up to the threshold value
// This matches the reference's tgt_encode
func (tt *TagTree) Encode(bw BitWriter, x, y, threshold int) error {
	if x < 0 || x >= tt.width || y < 0 || y >= tt.height {
		return fmt.Errorf("tag tree position out of bounds: (%d,%d) not in [0,%d)x[0,%d)",
			x, y, tt.width, tt.height)
	}

	// Build stack from leaf to root
	type nodePos struct{ level, idx int }
	var stackBuf [16]nodePos
	stack := stackBuf[:0]
	if tt.levels > len(stackBuf) {
		stack = make([]nodePos, 0, tt.levels)
	}

	// Start at leaf
	px, py := x, y
	for level := 0; level < tt.levels; level++ {
		stack = append(stack, nodePos{level: level, idx: py*tt.data[level] + px})
		if level < tt.levels-1 {
			px = px / 2
			py = py / 2
		}
	}

	// Process from root to leaf with low value propagation
	// This matches the reference's algorithm exactly
	low := 0 // Start with low=0 at root
	for i := len(stack) - 1; i >= 0; i-- {
		node := stack[i]
		off := tt.data[tt.levels+node.level] + node.idx

		// Propagate low value from parent to child
		// If parent's low is higher, update current node's low
		if low > tt.low[off] {
			tt.low[off] = low
		} else {
			low = tt.low[off]
		}

		// Encode bits while low < threshold and low < node value
		for low < threshold {
			if low >= tt.nodes[off] {
				// Value is exactly known
				if tt.known[off] == 0 {
					// Write 1 bit to indicate we've reached the exact value
					if err := bw.WriteBit(1); err != nil {
						return err
					}
					tt.known[off] = 1
				}
				break
			}
			// Write 0 bit to indicate value is greater than low
			if err := bw.WriteBit(0); err != nil {
				return err
			}
			low++
		}

		// Update low bound for current node
		tt.low[off] = low
	}

	return nil
}

// TagTreeDecoder is an alias for TagTree for backward compatibility
type TagTreeDecoder = TagTree

// NewTagTreeDecoder creates a new tag tree decoder (alias for backward compatibility)
func NewTagTreeDecoder(tree *TagTree) *TagTreeDecoder {
	return tree
}

// DecodeInclusion decodes code-block inclusion information from tag tree
// Returns (included, firstLayer, error)
// If included=false, firstLayer=-1 (not yet known)
// If included=true, firstLayer is the layer where code-block is first included
func (tt *TagTree) DecodeInclusion(x, y, currentLayer int, readBit func() (int, error)) (bool, int, error) {
	// Create a bit reader wrapper
	br := &bitReaderFunc{readBit: readBit}

	// Decode tag tree value up to currentLayer+1
	value, err := tt.Decode(br, x, y, currentLayer+1)
	if err != nil {
		return false, -1, err
	}

	// If value > currentLayer, code-block is not included in this layer
	if value > currentLayer {
		return false, -1, nil
	}

	// Code-block is included, value is the first layer
	return true, value, nil
}

// DecodeZeroBitPlanes decodes the number of zero bit-planes using tag tree
func (tt *TagTree) DecodeZeroBitPlanes(x, y int, readBit func() (int, error)) (int, error) {
	// Create a bit reader wrapper
	br := &bitReaderFunc{readBit: readBit}

	// Decode tag tree value (no threshold, read until completion)
	zbp, err := tt.Decode(br, x, y, 32) // 32 is arbitrary high threshold
	if err != nil {
		return 0, err
	}

	return zbp, nil
}

// bitReaderFunc wraps a function to implement BitReader interface
type bitReaderFunc struct {
	readBit func() (int, error)
}

func (br *bitReaderFunc) ReadBit() (int, error) {
	return br.readBit()
}

// PacketBitReader wraps a byte slice and provides bit-by-bit reading
type PacketBitReader struct {
	data   []byte
	offset int // Byte offset
	bitPos int // Bit position within current byte (0-7, MSB first)
}

// NewPacketBitReader creates a new bit reader
func NewPacketBitReader(data []byte) *PacketBitReader {
	return &PacketBitReader{
		data:   data,
		offset: 0,
		bitPos: 0,
	}
}

// ReadBit reads a single bit (MSB first)
func (pbr *PacketBitReader) ReadBit() (int, error) {
	if pbr.offset >= len(pbr.data) {
		return 0, fmt.Errorf("end of packet data")
	}

	// Read bit at current position (MSB = bit 7)
	bit := int((pbr.data[pbr.offset] >> (7 - pbr.bitPos)) & 1)

	// Advance to next bit
	pbr.bitPos++
	if pbr.bitPos >= 8 {
		pbr.bitPos = 0
		pbr.offset++
	}

	return bit, nil
}

// ReadBits reads n bits and returns them as an integer (MSB first)
func (pbr *PacketBitReader) ReadBits(n int) (int, error) {
	if n <= 0 {
		return 0, nil
	}
	if n > 32 {
		return 0, fmt.Errorf("cannot read more than 32 bits at once")
	}

	value := 0
	for i := 0; i < n; i++ {
		bit, err := pbr.ReadBit()
		if err != nil {
			return 0, err
		}
		value = (value << 1) | bit
	}

	return value, nil
}

// ByteAlign aligns to the next byte boundary
func (pbr *PacketBitReader) ByteAlign() {
	if pbr.bitPos != 0 {
		pbr.bitPos = 0
		pbr.offset++
	}
}

// Position returns the current byte offset and bit position
func (pbr *PacketBitReader) Position() (byteOffset, bitPos int) {
	return pbr.offset, pbr.bitPos
}

// Seek sets the position to the specified byte offset
func (pbr *PacketBitReader) Seek(offset int) {
	pbr.offset = offset
	pbr.bitPos = 0
}

// Remaining returns the number of bytes remaining
func (pbr *PacketBitReader) Remaining() int {
	remaining := len(pbr.data) - pbr.offset
	if pbr.bitPos > 0 {
		remaining-- // Current byte is partially consumed
	}
	if remaining < 0 {
		return 0
	}
	return remaining
}
