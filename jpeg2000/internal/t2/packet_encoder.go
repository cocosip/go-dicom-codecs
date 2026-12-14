package t2

import (
	"bytes"
	"fmt"
	"sort"
)

// PacketEncoder encodes JPEG 2000 packets
// Reference: ISO/IEC 15444-1:2019 Annex B
type PacketEncoder struct {
	// Encoding parameters
	numComponents  int
	numLayers      int
	numResolutions int
	progression    ProgressionOrder

	// Precinct information
	precincts      map[int]map[int]map[int][]*Precinct // [component][resolution][precinct]
	sortedKeys     map[[2]int]sortedKeysEntry         // precinct index order per component and resolution
	passLenScratch []int                              // per-pass lengths of the code block being header-coded

	// Geometry parameters (for position-based progression)
	tileX0, tileY0  int
	tileX1, tileY1  int
	compDx          []int
	compDy          []int
	compBounds      []componentBounds
	precinctWidths  []int
	precinctHeights []int

	// Output buffer
	packets []Packet

	// streamBody leaves Packet.Body nil: the code-block contributions stay in
	// CodeBlockIncls and callers stream them from there.
	streamBody bool

	// htHeaders writes the HT packet header: every code-block carries a zero
	// bit-plane tree value (empty blocks included), which is what the HT
	// encoder emits. The classic tree leaves empty blocks unset.
	htHeaders bool

	// Per-packet scratch, reused across the whole tile: the header bit writer,
	// the band-ordered precinct list and the pass-length buffer.
	headerBuf    *bioWriter
	orderScratch []*Precinct

	// Measurement mode: the rate allocator probes candidate selections over and
	// over and only wants the byte total, so the packets, their bodies and their
	// inclusion records stay in scratch instead of being allocated per probe.
	measureOnly   bool
	measuredBytes int
	cbInclScratch []CodeBlockIncl
	headerScratch []byte
}

// NewPacketEncoder creates a new packet encoder
func NewPacketEncoder(numComponents, numLayers, numResolutions int, progression ProgressionOrder) *PacketEncoder {
	return &PacketEncoder{
		numComponents:  numComponents,
		numLayers:      numLayers,
		numResolutions: numResolutions,
		progression:    progression,
		precincts:      make(map[int]map[int]map[int][]*Precinct),
	}
}

// SetStreamedPacketBody leaves encoded packets' Body nil, so callers read the
// code-block contributions from CodeBlockIncls instead of a second copy.
func (pe *PacketEncoder) SetStreamedPacketBody(stream bool) {
	pe.streamBody = stream
}

// StreamsPacketBody reports whether encoded packets leave Body nil.
func (pe *PacketEncoder) StreamsPacketBody() bool {
	return pe.streamBody
}

// SetMeasureOnly makes packet encoding accumulate byte lengths instead of
// materializing packets. The tag trees still advance exactly as they would, so
// MeasuredBytes reports the same total the materialized packets would carry.
func (pe *PacketEncoder) SetMeasureOnly(measure bool) {
	pe.measureOnly = measure
}

// MeasuredBytes returns the header and body bytes of the packets encoded since
// the last EncodePacketsToLayer while measuring.
func (pe *PacketEncoder) MeasuredBytes() int {
	return pe.measuredBytes
}

// keepPacket stores an encoded packet for the caller, unless this encoder is
// only measuring lengths.
func (pe *PacketEncoder) keepPacket(packet Packet) {
	if pe.measureOnly {
		return
	}
	pe.packets = append(pe.packets, packet)
}

// SetHTHeaders selects the HT packet header tree rules: empty code-blocks also
// carry a zero bit-plane value, which lowers the tree parents to zero and
// matches the HT encoder's bit layout.
func (pe *PacketEncoder) SetHTHeaders(ht bool) {
	pe.htHeaders = ht
}

// ResetState clears per-encode state (included flags, length counters, tag trees).
// This is needed when EncodePackets is called multiple times for rate-control refinement.
func (pe *PacketEncoder) ResetState() {
	pe.packets = nil
	pe.forEachPrecinct(func(precinct *Precinct) {
		// The tag trees keep their shape across passes and are reset by
		// ResetEncoding at layer 0, so dropping them here would only force
		// every precinct to build them again.
		if precinct.InclTree != nil {
			precinct.InclTree.ResetEncoding()
		}
		if precinct.ZBPTree != nil {
			precinct.ZBPTree.ResetEncoding()
		}
		for _, cb := range precinct.CodeBlocks {
			cb.Included = false
			cb.NumLenBits = 0
		}
	})
}

// forEachPrecinct visits every precinct of the encoder in map order.
func (pe *PacketEncoder) forEachPrecinct(visit func(*Precinct)) {
	for _, resMap := range pe.precincts {
		for _, precMap := range resMap {
			for _, precincts := range precMap {
				for _, precinct := range precincts {
					if precinct != nil {
						visit(precinct)
					}
				}
			}
		}
	}
}

// releaseTagTrees returns every precinct's tag trees to the pool. Packets keep
// no reference to a tree, so this can run as soon as the last packet of a tile
// is written; a later encode acquires and resets the trees again.
func (pe *PacketEncoder) releaseTagTrees() {
	pe.forEachPrecinct(func(precinct *Precinct) {
		releaseTagTree(precinct.InclTree)
		releaseTagTree(precinct.ZBPTree)
		precinct.InclTree, precinct.ZBPTree = nil, nil
	})
}

// SetImageDimensions sets the tile bounds for progression ordering.
func (pe *PacketEncoder) SetImageDimensions(width, height int) {
	pe.tileX0 = 0
	pe.tileY0 = 0
	pe.tileX1 = width
	pe.tileY1 = height
}

// SetTileBounds sets the tile bounds in reference grid coordinates.
func (pe *PacketEncoder) SetTileBounds(x0, y0, x1, y1 int) {
	pe.tileX0 = x0
	pe.tileY0 = y0
	pe.tileX1 = x1
	pe.tileY1 = y1
}

// SetComponentSampling sets the sampling factors for a component.
func (pe *PacketEncoder) SetComponentSampling(component, dx, dy int) {
	if component < 0 || component >= pe.numComponents {
		return
	}
	if pe.compDx == nil {
		pe.compDx = make([]int, pe.numComponents)
	}
	if pe.compDy == nil {
		pe.compDy = make([]int, pe.numComponents)
	}
	pe.compDx[component] = dx
	pe.compDy[component] = dy
}

// SetComponentBounds sets the tile-component bounds for a component.
func (pe *PacketEncoder) SetComponentBounds(component, x0, y0, x1, y1 int) {
	if component < 0 || component >= pe.numComponents {
		return
	}
	if pe.compBounds == nil {
		pe.compBounds = make([]componentBounds, pe.numComponents)
	}
	pe.compBounds[component] = componentBounds{x0: x0, y0: y0, x1: x1, y1: y1}
}

// SetPrecinctSizes sets per-resolution precinct sizes (in pixels).
func (pe *PacketEncoder) SetPrecinctSizes(widths, heights []int) {
	pe.precinctWidths = append([]int(nil), widths...)
	pe.precinctHeights = append([]int(nil), heights...)
}

// AddCodeBlock adds a code-block to a precinct
func (pe *PacketEncoder) AddCodeBlock(component, resolution, precinctIdx int, codeBlock *PrecinctCodeBlock) {
	// Ensure maps exist
	if pe.precincts[component] == nil {
		pe.precincts[component] = make(map[int]map[int][]*Precinct)
	}
	if pe.precincts[component][resolution] == nil {
		pe.precincts[component][resolution] = make(map[int][]*Precinct)
	}
	if pe.precincts[component][resolution][precinctIdx] == nil {
		pe.precincts[component][resolution][precinctIdx] = []*Precinct{}
	}

	// Add code-block to precinct (one precinct per band)
	var precinct *Precinct
	for _, p := range pe.precincts[component][resolution][precinctIdx] {
		if p.SubbandIdx == codeBlock.Band {
			precinct = p
			break
		}
	}
	if precinct == nil {
		precinct = &Precinct{
			Index:      precinctIdx,
			SubbandIdx: codeBlock.Band,
			CodeBlocks: make([]*PrecinctCodeBlock, 0),
		}
		pe.precincts[component][resolution][precinctIdx] = append(
			pe.precincts[component][resolution][precinctIdx],
			precinct,
		)
	}

	// Add code-block to precinct
	precinct.CodeBlocks = append(precinct.CodeBlocks, codeBlock)

	// Update grid dimensions based on code-block position
	if codeBlock.CBX+1 > precinct.NumCodeBlocksX {
		precinct.NumCodeBlocksX = codeBlock.CBX + 1
	}
	if codeBlock.CBY+1 > precinct.NumCodeBlocksY {
		precinct.NumCodeBlocksY = codeBlock.CBY + 1
	}
}

// EncodePackets encodes all packets according to progression order
func (pe *PacketEncoder) EncodePackets() ([]Packet, error) {
	if pe.measureOnly {
		pe.resetMeasurement()
	} else {
		pe.packets = make([]Packet, 0)
	}
	return pe.encodePacketsToLayer(pe.numLayers)
}

// EncodePacketsToLayer encodes packets up to maxLayers, mirroring the reference's
// THRESH_CALC path where rate allocation measures packets through layno + 1.
func (pe *PacketEncoder) EncodePacketsToLayer(maxLayers int) ([]Packet, error) {
	if maxLayers < 0 {
		maxLayers = 0
	}
	if maxLayers > pe.numLayers {
		maxLayers = pe.numLayers
	}
	if pe.measureOnly {
		pe.resetMeasurement()
	} else {
		pe.packets = make([]Packet, 0)
	}
	return pe.encodePacketsToLayer(maxLayers)
}

// resetMeasurement starts a new measurement run with no bytes counted.
func (pe *PacketEncoder) resetMeasurement() {
	pe.measuredBytes = 0
	pe.packets = nil
}

func (pe *PacketEncoder) encodePacketsToLayer(maxLayers int) ([]Packet, error) {
	defer pe.releaseTagTrees()
	// The packet count follows from the precinct grid, and the rate allocator
	// calls this path once per measured layer, so the slice is sized once
	// instead of reallocating through thousands of appends.
	if !pe.measureOnly {
		pe.packets = make([]Packet, 0, pe.packetCount(maxLayers))
	}
	switch pe.progression {
	case ProgressionLRCP:
		return pe.encodeLRCP(maxLayers)
	case ProgressionRLCP:
		return pe.encodeRLCP(maxLayers)
	case ProgressionRPCL:
		return pe.encodeRPCL(maxLayers)
	case ProgressionPCRL:
		return pe.encodePCRL(maxLayers)
	case ProgressionCPRL:
		return pe.encodeCPRL(maxLayers)
	default:
		return nil, fmt.Errorf("unsupported progression order: %v", pe.progression)
	}
}

// packetCount returns how many packets encoding maxLayers layers produces: one
// for every precinct of every component and resolution in every layer, which is
// the order-independent count every progression order emits.
func (pe *PacketEncoder) packetCount(maxLayers int) int {
	n := 0
	for layer := 0; layer < maxLayers; layer++ {
		for res := 0; res < pe.numResolutions; res++ {
			for comp := 0; comp < pe.numComponents; comp++ {
				if pe.precincts[comp] == nil || pe.precincts[comp][res] == nil {
					continue
				}
				n += len(pe.precincts[comp][res])
			}
		}
	}
	return n
}

// encodeLRCP encodes packets in Layer-Resolution-Component-Position order
func (pe *PacketEncoder) encodeLRCP(maxLayers int) ([]Packet, error) {
	for layer := 0; layer < maxLayers; layer++ {
		for res := 0; res < pe.numResolutions; res++ {
			for comp := 0; comp < pe.numComponents; comp++ {
				// Get precincts for this component/resolution
				if pe.precincts[comp] == nil || pe.precincts[comp][res] == nil {
					continue
				}

				for _, precinctIdx := range pe.sortedPrecincts(comp, res) {
					precincts := pe.getPrecincts(comp, res, precinctIdx)
					if len(precincts) == 0 {
						continue
					}
					packet, err := pe.encodePacket(layer, res, comp, precinctIdx, precincts)
					if err != nil {
						return nil, fmt.Errorf("failed to encode packet (L=%d,R=%d,C=%d,P=%d): %w",
							layer, res, comp, precinctIdx, err)
					}
					pe.keepPacket(packet)
				}
			}
		}
	}

	return pe.packets, nil
}

// encodeRLCP encodes packets in Resolution-Layer-Component-Position order
func (pe *PacketEncoder) encodeRLCP(maxLayers int) ([]Packet, error) {
	for res := 0; res < pe.numResolutions; res++ {
		for layer := 0; layer < maxLayers; layer++ {
			for comp := 0; comp < pe.numComponents; comp++ {
				// Get precincts for this component/resolution
				if pe.precincts[comp] == nil || pe.precincts[comp][res] == nil {
					continue
				}

				for _, precinctIdx := range pe.sortedPrecincts(comp, res) {
					precincts := pe.getPrecincts(comp, res, precinctIdx)
					if len(precincts) == 0 {
						continue
					}
					packet, err := pe.encodePacket(layer, res, comp, precinctIdx, precincts)
					if err != nil {
						return nil, fmt.Errorf("failed to encode packet (R=%d,L=%d,C=%d,P=%d): %w",
							res, layer, comp, precinctIdx, err)
					}
					pe.keepPacket(packet)
				}
			}
		}
	}

	return pe.packets, nil
}

// encodeRPCL encodes packets in Resolution-Position-Component-Layer order
func (pe *PacketEncoder) encodeRPCL(maxLayers int) ([]Packet, error) {
	posMaps := pe.buildPositionMaps()
	for res := 0; res < pe.numResolutions; res++ {
		positions := posMaps.byRes[res]
		for _, pos := range positions {
			for comp := 0; comp < pe.numComponents; comp++ {
				resMap := posMaps.byCompRes[comp][res]
				if resMap == nil {
					continue
				}
				precinctIdx, ok := resMap[pos]
				if !ok {
					continue
				}
				for layer := 0; layer < maxLayers; layer++ {
					precincts := pe.getPrecincts(comp, res, precinctIdx)
					if len(precincts) == 0 {
						continue
					}
					packet, err := pe.encodePacket(layer, res, comp, precinctIdx, precincts)
					if err != nil {
						return nil, fmt.Errorf("failed to encode packet (R=%d,P=%d,C=%d,L=%d): %w",
							res, precinctIdx, comp, layer, err)
					}
					pe.keepPacket(packet)
				}
			}
		}
	}
	return pe.packets, nil
}

// encodePCRL encodes packets in Position-Component-Resolution-Layer order
func (pe *PacketEncoder) encodePCRL(maxLayers int) ([]Packet, error) {
	posMaps := pe.buildPositionMaps()
	for _, pos := range posMaps.all {
		for comp := 0; comp < pe.numComponents; comp++ {
			for res := 0; res < pe.numResolutions; res++ {
				resMap := posMaps.byCompRes[comp][res]
				if resMap == nil {
					continue
				}
				precinctIdx, ok := resMap[pos]
				if !ok {
					continue
				}
				for layer := 0; layer < maxLayers; layer++ {
					precincts := pe.getPrecincts(comp, res, precinctIdx)
					if len(precincts) == 0 {
						continue
					}
					packet, err := pe.encodePacket(layer, res, comp, precinctIdx, precincts)
					if err != nil {
						return nil, fmt.Errorf("failed to encode packet (P=%d,C=%d,R=%d,L=%d): %w",
							precinctIdx, comp, res, layer, err)
					}
					pe.keepPacket(packet)
				}
			}
		}
	}
	return pe.packets, nil
}

// encodeCPRL encodes packets in Component-Position-Resolution-Layer order
func (pe *PacketEncoder) encodeCPRL(maxLayers int) ([]Packet, error) {
	posMaps := pe.buildPositionMaps()
	for comp := 0; comp < pe.numComponents; comp++ {
		positions := posMaps.byComp[comp]
		for _, pos := range positions {
			for res := 0; res < pe.numResolutions; res++ {
				resMap := posMaps.byCompRes[comp][res]
				if resMap == nil {
					continue
				}
				precinctIdx, ok := resMap[pos]
				if !ok {
					continue
				}
				for layer := 0; layer < maxLayers; layer++ {
					precincts := pe.getPrecincts(comp, res, precinctIdx)
					if len(precincts) == 0 {
						continue
					}
					packet, err := pe.encodePacket(layer, res, comp, precinctIdx, precincts)
					if err != nil {
						return nil, fmt.Errorf("failed to encode packet (C=%d,P=%d,R=%d,L=%d): %w",
							comp, precinctIdx, res, layer, err)
					}
					pe.keepPacket(packet)
				}
			}
		}
	}
	return pe.packets, nil
}

// Helpers to keep precinct traversal deterministic (sorted keys)
// sortedKeysEntry caches the sorted precinct indices for one component and
// resolution. count guards the cache: AddCodeBlock changes the precinct map
// length, which invalidates the entry without touching this code.
type sortedKeysEntry struct {
	count int
	keys  []int
}

func (pe *PacketEncoder) sortedPrecincts(comp, res int) []int {
	precinctMap := pe.precincts[comp][res]
	if len(precinctMap) == 0 {
		return make([]int, 0)
	}
	key := [2]int{comp, res}
	if cached, ok := pe.sortedKeys[key]; ok && cached.count == len(precinctMap) {
		return cached.keys
	}
	keys := make([]int, 0, len(precinctMap))
	for k := range precinctMap {
		keys = append(keys, k)
	}
	sort.Ints(keys)
	if pe.sortedKeys == nil {
		pe.sortedKeys = make(map[[2]int]sortedKeysEntry)
	}
	pe.sortedKeys[key] = sortedKeysEntry{count: len(precinctMap), keys: keys}
	return keys
}

func (pe *PacketEncoder) getPrecincts(comp, res, precinctIdx int) []*Precinct {
	if pe.precincts[comp] == nil || pe.precincts[comp][res] == nil {
		return nil
	}
	return pe.precincts[comp][res][precinctIdx]
}

// headerBuffer returns the packet header writer, cleared for the next packet.
func (pe *PacketEncoder) headerBuffer() *bioWriter {
	if pe.headerBuf == nil {
		pe.headerBuf = newBioWriter()
		return pe.headerBuf
	}
	return pe.headerBuf.reset()
}

func (pe *PacketEncoder) componentSamplingFor(component int) (int, int) {
	dx := 1
	dy := 1
	if component >= 0 && component < len(pe.compDx) && pe.compDx[component] > 0 {
		dx = pe.compDx[component]
	}
	if component >= 0 && component < len(pe.compDy) && pe.compDy[component] > 0 {
		dy = pe.compDy[component]
	}
	return dx, dy
}

func (pe *PacketEncoder) componentBoundsFor(component int) componentBounds {
	if component >= 0 && component < len(pe.compBounds) {
		b := pe.compBounds[component]
		if b.x1 != 0 || b.y1 != 0 {
			return b
		}
	}

	dx, dy := pe.componentSamplingFor(component)
	x0 := ceilDiv(pe.tileX0, dx)
	y0 := ceilDiv(pe.tileY0, dy)
	x1 := ceilDiv(pe.tileX1, dx)
	y1 := ceilDiv(pe.tileY1, dy)
	return componentBounds{x0: x0, y0: y0, x1: x1, y1: y1}
}

func (pe *PacketEncoder) precinctSizeForResolution(resolution int) (int, int) {
	pw := 0
	ph := 0
	if resolution >= 0 {
		if resolution < len(pe.precinctWidths) {
			pw = pe.precinctWidths[resolution]
		}
		if resolution < len(pe.precinctHeights) {
			ph = pe.precinctHeights[resolution]
		}
	}
	if pw == 0 {
		pw = 1 << 15
	}
	if ph == 0 {
		ph = 1 << 15
	}
	return pw, ph
}

func (pe *PacketEncoder) buildPositionMaps() *positionMaps {
	return buildPositionMaps(positionInputs{
		numComponents:     pe.numComponents,
		numResolutions:    pe.numResolutions,
		precinctIndices:   pe.sortedPrecincts,
		componentBounds:   pe.componentBoundsFor,
		componentSampling: pe.componentSamplingFor,
		precinctSize:      pe.precinctSizeForResolution,
	})
}

// encodePacket encodes a single packet
func (pe *PacketEncoder) encodePacket(layer, resolution, component, precinctIdx int, precincts []*Precinct) (Packet, error) {
	packet := Packet{
		LayerIndex:      layer,
		ResolutionLevel: resolution,
		ComponentIndex:  component,
		PrecinctIndex:   precinctIdx,
		HeaderPresent:   false,
	}

	ordered := pe.orderPrecinctsByBand(precincts, resolution)

	// Encode packet header with tag-tree encoding (aligned with reference)
	// This properly handles PassLengths and TERMALL metadata for multi-layer encoding
	header, cbIncls, err := pe.encodePacketHeader(ordered, layer)
	if err != nil {
		return packet, fmt.Errorf("failed to encode packet header: %w", err)
	}
	packet.Header = header
	packet.CodeBlockIncls = cbIncls
	packet.HeaderPresent = len(header) > 0

	if pe.measureOnly {
		bodyLen := 0
		for i := range cbIncls {
			if cbIncls[i].Included {
				bodyLen += len(cbIncls[i].Data)
			}
		}
		pe.measuredBytes += len(header) + bodyLen
		return Packet{}, nil
	}

	if !pe.streamBody {
		// Encode packet body (code-block contributions for this layer). Sizing
		// the buffer from the contributions keeps it to a single allocation.
		bodyLen := 0
		for i := range cbIncls {
			if cbIncls[i].Included {
				bodyLen += len(cbIncls[i].Data)
			}
		}
		var body []byte
		if bodyLen > 0 {
			body = make([]byte, 0, bodyLen)
			for i := range cbIncls {
				if cbIncls[i].Included {
					body = append(body, cbIncls[i].Data...)
				}
			}
		}
		packet.Body = body
	}

	return packet, nil
}

// orderPrecinctsByBand lists the precincts of one resolution in band order,
// reusing the encoder's scratch slice.
func (pe *PacketEncoder) orderPrecinctsByBand(precincts []*Precinct, resolution int) []*Precinct {
	if len(precincts) == 0 {
		return nil
	}

	ordered := pe.orderScratch[:0]
	if cap(ordered) < len(precincts) {
		ordered = make([]*Precinct, 0, len(precincts))
	}
	first, last := 1, 4
	if resolution == 0 {
		first, last = 0, 1
	}
	for band := first; band < last; band++ {
		for _, precinct := range precincts {
			if precinct != nil && precinct.SubbandIdx == band {
				ordered = append(ordered, precinct)
			}
		}
	}

	pe.orderScratch = ordered
	return ordered
}

// bitWriter helps with bit-level writing
type bitWriter struct {
	buf      *bytes.Buffer
	bitBuf   byte
	bitCount int
}

func newBitWriter(buf *bytes.Buffer) *bitWriter {
	return &bitWriter{buf: buf}
}

func (bw *bitWriter) writeBit(bit int) {
	if bit != 0 {
		bw.bitBuf |= 1 << (7 - bw.bitCount)
	}
	bw.bitCount++

	if bw.bitCount == 8 {
		bw.buf.WriteByte(bw.bitBuf)
		bw.bitBuf = 0
		bw.bitCount = 0
	}
}

// WriteBit writes a single bit (implements BitWriter interface)
func (bw *bitWriter) WriteBit(bit int) error {
	bw.writeBit(bit)
	return nil
}

// writeBits writes n bits from value (MSB first)
func (bw *bitWriter) writeBits(value, n int) {
	for i := n - 1; i >= 0; i-- {
		bit := (value >> i) & 1
		bw.writeBit(bit)
	}
}

func (bw *bitWriter) flush() {
	if bw.bitCount > 0 {
		bw.buf.WriteByte(bw.bitBuf)
		bw.bitBuf = 0
		bw.bitCount = 0
	}
}

// encodePacketHeaderLayered encodes a packet header for multi-layer support
// This version properly handles layer-specific pass allocation
func (pe *PacketEncoder) encodePacketHeaderLayered(precinct *Precinct, layer int, _ int) ([]byte, []CodeBlockIncl) {
	header := &bytes.Buffer{}
	cbIncls := make([]CodeBlockIncl, 0)

	bitBuf := newBitWriter(header)

	includedCount := 0

	for _, cb := range precinct.CodeBlocks {
		// Determine if this code-block is included in this layer
		included := false
		newPasses := 0

		if cb.LayerData != nil && layer < len(cb.LayerData) {
			// Multi-layer data available
			if layer < len(cb.LayerPasses) {
				totalPasses := cb.LayerPasses[layer]
				prevPasses := 0
				if layer > 0 {
					prevPasses = cb.LayerPasses[layer-1]
				}
				newPasses = totalPasses - prevPasses
				included = newPasses > 0
			}
		} else {
			// Fallback: use old single-layer method
			hasData := len(cb.Data) > 0
			included = hasData
			newPasses = cb.NumPassesTotal
		}

		firstIncl := !cb.Included && included

		cbIncl := CodeBlockIncl{
			Included:       included,
			FirstInclusion: firstIncl,
		}

		// Write inclusion bit
		if included {
			bitBuf.writeBit(1)
			includedCount++
		} else {
			bitBuf.writeBit(0)
			cbIncls = append(cbIncls, cbIncl)
			continue
		}

		// If first inclusion, encode zero bitplanes
		if firstIncl {
			zbp := cb.ZeroBitPlanes
			for zbp > 0 {
				bitBuf.writeBit(0)
				zbp--
			}
			bitBuf.writeBit(1) // Termination bit
			cb.Included = true
		}

		// Encode number of coding passes for this layer
		cbIncl.NumPasses = newPasses

		// Encode number of passes (simplified unary code)
		for i := 0; i < newPasses; i++ {
			if i < newPasses-1 {
				bitBuf.writeBit(0)
			} else {
				bitBuf.writeBit(1)
			}
		}

		// Get data for this layer
		var layerData []byte

		if cb.LayerData != nil && layer < len(cb.LayerData) {
			// Multi-layer: use pre-calculated layer data (incremental)
			layerData = cb.LayerData[layer]
		} else {
			// Fallback to single-layer data
			layerData = cb.Data
		}

		dataLen := len(layerData)
		cbIncl.Data = layerData

		// Copy PassLengths for multi-layer support
		// In multi-layer mode, extract only the pass lengths for this layer
		if cb.LayerData != nil && layer < len(cb.LayerPasses) {
			// Get the range of passes for this layer
			totalPasses := cb.LayerPasses[layer]
			prevPasses := 0
			if layer > 0 {
				prevPasses = cb.LayerPasses[layer-1]
			}

			// Extract pass lengths for this layer's passes
			// Convert from absolute to relative (within this layer's data)
			if totalPasses <= len(cb.PassLengths) {
				layerPassLengths := make([]int, totalPasses-prevPasses)
				baseOffset := 0
				if prevPasses > 0 && prevPasses <= len(cb.PassLengths) {
					baseOffset = cb.PassLengths[prevPasses-1]
				}
				for i := prevPasses; i < totalPasses && i < len(cb.PassLengths); i++ {
					layerPassLengths[i-prevPasses] = cb.PassLengths[i] - baseOffset
				}
				cbIncl.PassLengths = layerPassLengths

			}
		} else {
			// Single layer: use all pass lengths as-is
			cbIncl.PassLengths = cb.PassLengths
		}
		cbIncl.UseTERMALL = cb.UseTERMALL

		// Calculate total DataLength including metadata
		if cbIncl.UseTERMALL && len(cbIncl.PassLengths) > 0 {
			metadataBytes := 1 + len(cbIncl.PassLengths)*2
			cbIncl.DataLength = dataLen + metadataBytes
		} else {
			cbIncl.DataLength = dataLen
		}

		// Encode length (16-bit fixed for simplicity)
		// This encodes the TOTAL length (metadata + data) in TERMALL mode
		encodedLength := cbIncl.DataLength

		for i := 15; i >= 0; i-- {
			bit := (encodedLength >> i) & 1
			bitBuf.writeBit(bit)
		}

		cbIncls = append(cbIncls, cbIncl)
	}

	// Flush remaining bits
	bitBuf.flush()

	headerBytes := header.Bytes()

	return headerBytes, cbIncls
}

// GetPackets returns the encoded packets
func (pe *PacketEncoder) GetPackets() []Packet {
	return pe.packets
}
