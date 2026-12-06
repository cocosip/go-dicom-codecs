package t2

import (
	"bytes"
	"slices"
	"testing"
)

// addShapeBlocks fills one component with a cols x rows grid of code-blocks
// inside a single precinct of the first resolution.
func addShapeBlocks(enc *PacketEncoder, comp, cols, rows int) {
	for y := 0; y < rows; y++ {
		for x := 0; x < cols; x++ {
			enc.AddCodeBlock(comp, 0, 0, &PrecinctCodeBlock{
				Index:          y*cols + x,
				X0:             x * 32,
				Y0:             y * 32,
				X1:             x*32 + 32,
				Y1:             y*32 + 32,
				CBX:            x,
				CBY:            y,
				ZeroBitPlanes:  (x + 2*y) % 4,
				NumPassesTotal: 1,
				Data:           []byte{byte(x + y)},
			})
		}
	}
}

// drainTagTreePool empties the recycle pool so the next encoder builds its
// trees from scratch.
func drainTagTreePool() {
	for {
		if tagTreePool.Get() == nil {
			return
		}
	}
}

// TestTagTreeInitResetsRecycledState proves a tree re-initialised for a smaller
// shape starts exactly like a new one, whatever its previous state was.
func TestTagTreeInitResetsRecycledState(t *testing.T) {
	used := NewTagTree(3, 2)
	used.SetValue(2, 1, 3)
	if err := used.Encode(&bitCollector{}, 2, 1, 9); err != nil {
		t.Fatalf("Encode on the first shape failed: %v", err)
	}

	used.init(1, 1)
	fresh := NewTagTree(1, 1)

	if !slices.Equal(used.nodes, fresh.nodes) || !slices.Equal(used.low, fresh.low) ||
		!slices.Equal(used.known, fresh.known) {
		t.Fatal("re-initialised tree kept node state from the previous shape")
	}
	if !slices.Equal(used.data, fresh.data) {
		t.Fatal("re-initialised tree kept level layout from the previous shape")
	}
}

// TestPacketEncoderRecycledTagTreesMatchFreshEncoder encodes two different
// precinct shapes back to back through the same encoder after another encoder
// has filled the tree pool, and checks every packet header against a freshly
// built encoder that never saw a recycled tree.
func TestPacketEncoderRecycledTagTreesMatchFreshEncoder(t *testing.T) {
	// Seed the pool with a shape that neither compared encoder uses.
	drainTagTreePool()
	seedEnc := NewPacketEncoder(1, 1, 1, ProgressionLRCP)
	addShapeBlocks(seedEnc, 0, 3, 2)
	if _, err := seedEnc.EncodePackets(); err != nil {
		t.Fatalf("seed encode failed: %v", err)
	}

	// A 1x1 precinct followed by a 2x2 precinct through one encoder.
	reusedEnc := NewPacketEncoder(2, 1, 1, ProgressionLRCP)
	addShapeBlocks(reusedEnc, 0, 1, 1)
	addShapeBlocks(reusedEnc, 1, 2, 2)
	reused, err := reusedEnc.EncodePackets()
	if err != nil {
		t.Fatalf("reused-tree encode failed: %v", err)
	}
	if len(reused) != 2 {
		t.Fatalf("expected 2 packets, got %d", len(reused))
	}

	freshHeader := func(cols, rows int) []byte {
		drainTagTreePool()
		enc := NewPacketEncoder(1, 1, 1, ProgressionLRCP)
		addShapeBlocks(enc, 0, cols, rows)
		packets, err := enc.EncodePackets()
		if err != nil {
			t.Fatalf("fresh encode failed: %v", err)
		}
		if len(packets) != 1 {
			t.Fatalf("expected 1 fresh packet, got %d", len(packets))
		}
		return packets[0].Header
	}

	if want := freshHeader(1, 1); !bytes.Equal(reused[0].Header, want) {
		t.Errorf("1x1 precinct header after reuse = %x, want %x", reused[0].Header, want)
	}
	if want := freshHeader(2, 2); !bytes.Equal(reused[1].Header, want) {
		t.Errorf("2x2 precinct header after reuse = %x, want %x", reused[1].Header, want)
	}
}
