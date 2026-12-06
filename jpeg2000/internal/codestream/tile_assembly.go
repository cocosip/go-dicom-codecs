package codestream

import (
	"bytes"
	"encoding/binary"
	"fmt"

	cs "github.com/cocosip/go-dicom-codecs/jpeg2000/internal/common/codestream"
	j2kparams "github.com/cocosip/go-dicom-codecs/jpeg2000/internal/params"
	"github.com/cocosip/go-dicom-codecs/jpeg2000/internal/t2"
)

// TilePlan carries the codec-family half of the tile-part assembly: the
// transform and packet pipeline, the rate control, and the per-family writer
// for the SOT/header/SOD runs. The tile grid, the SOT framing and the
// rate-distortion loop itself are shared.
type TilePlan struct {
	// Header supplies the main-header state for the tile-part RGN segments.
	Header Header
	// RateControlled reports whether a byte budget applies to this encode.
	RateControlled func() bool
	// OriginalBytes is the uncompressed image size used as the rate-control
	// denominator.
	OriginalBytes func() int
	// Transform returns the quantized wavelet transform of one tile region.
	Transform func(x0, y0, width, height int) [][]int32
	// BuildPacketEncoder lays out the packets of a transformed tile.
	BuildPacketEncoder func(tile [][]int32, width, height int) (*t2.PacketEncoder, []*t2.PrecinctCodeBlock)
	// Release returns the transformed tile buffers to their pool.
	Release func(tile [][]int32)
	// ApplyGlobalRateDistortion allocates one trellis across all tiles.
	ApplyGlobalRateDistortion func(blocks []*t2.PrecinctCodeBlock, encs []*t2.PacketEncoder, origBytes, numTiles int)
	// PacketsToBytes serialises packet headers and bodies.
	PacketsToBytes func(packets []t2.Packet) []byte
	// WriteTile writes the SOT/header/SOD runs of one tile. The bounds are
	// already clipped to the image.
	WriteTile func(buf *bytes.Buffer, tileIdx, x0, y0, width, height int) error
}

type tileEncoding struct {
	idx       int
	width     int
	height    int
	packetEnc *t2.PacketEncoder
	blocks    []*t2.PrecinctCodeBlock
}

// TileGrid returns the tile geometry and tile count of the codestream.
func TileGrid(p *j2kparams.EncodeParams) (tileWidth, tileHeight, numTilesX, numTiles int) {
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

// TileBounds returns the image region covered by one tile. The last row and
// column are clipped to the image size.
func TileBounds(p *j2kparams.EncodeParams, tileIdx, tileWidth, tileHeight, numTilesX int) (int, int, int, int) {
	tileX := tileIdx % numTilesX
	tileY := tileIdx / numTilesX

	x0 := tileX * tileWidth
	y0 := tileY * tileHeight
	x1 := x0 + tileWidth
	y1 := y0 + tileHeight

	if x1 > p.Width {
		x1 = p.Width
	}
	if y1 > p.Height {
		y1 = p.Height
	}

	return x0, y0, x1, y1
}

// WriteTiles writes all tile data.
func WriteTiles(buf *bytes.Buffer, plan TilePlan) error {
	tileWidth, tileHeight, numTilesX, numTiles := TileGrid(plan.Header.Params)

	if numTiles > 1 && plan.RateControlled() {
		return writeTilesWithGlobalRateDistortion(buf, plan, tileWidth, tileHeight, numTilesX, numTiles)
	}

	// Write each tile
	for tileIdx := 0; tileIdx < numTiles; tileIdx++ {
		x0, y0, x1, y1 := TileBounds(plan.Header.Params, tileIdx, tileWidth, tileHeight, numTilesX)
		if err := plan.WriteTile(buf, tileIdx, x0, y0, x1-x0, y1-y0); err != nil {
			return fmt.Errorf("failed to write tile %d: %w", tileIdx, err)
		}
	}

	return nil
}

// writeTilesWithGlobalRateDistortion performs global PCRD allocation across
// tiles.
func writeTilesWithGlobalRateDistortion(buf *bytes.Buffer, plan TilePlan, tileWidth, tileHeight, numTilesX, numTiles int) error {
	tileEncodings := make([]tileEncoding, 0, numTiles)
	allBlocks := make([]*t2.PrecinctCodeBlock, 0)
	packetEncs := make([]*t2.PacketEncoder, 0, numTiles)

	for tileIdx := 0; tileIdx < numTiles; tileIdx++ {
		x0, y0, x1, y1 := TileBounds(plan.Header.Params, tileIdx, tileWidth, tileHeight, numTilesX)
		actualWidth := x1 - x0
		actualHeight := y1 - y0

		transformedData := plan.Transform(x0, y0, actualWidth, actualHeight)

		packetEnc, blocks := plan.BuildPacketEncoder(transformedData, actualWidth, actualHeight)
		plan.Release(transformedData)
		tileEncodings = append(tileEncodings, tileEncoding{
			idx:       tileIdx,
			width:     actualWidth,
			height:    actualHeight,
			packetEnc: packetEnc,
			blocks:    blocks,
		})
		allBlocks = append(allBlocks, blocks...)
		packetEncs = append(packetEncs, packetEnc)
	}

	if plan.RateControlled() {
		origBytes := plan.OriginalBytes()
		plan.ApplyGlobalRateDistortion(allBlocks, packetEncs, origBytes, numTiles)
	}

	for _, tile := range tileEncodings {
		tileBytes := []byte{0x00}
		if tile.packetEnc != nil {
			tile.packetEnc.ResetState()
			packets, err := tile.packetEnc.EncodePackets()
			if err == nil {
				tileBytes = plan.PacketsToBytes(packets)
			}
		}

		tileHeader := &bytes.Buffer{}
		if err := WriteRGN(tileHeader, plan.Header); err != nil {
			return fmt.Errorf("failed to write tile-part RGN: %w", err)
		}

		if err := binary.Write(buf, binary.BigEndian, cs.MarkerSOT); err != nil {
			return err
		}
		_ = binary.Write(buf, binary.BigEndian, uint16(10)) // Lsot

		_ = binary.Write(buf, binary.BigEndian, uint16(tile.idx)) // Isot
		tilePartLength := len(tileBytes) + tileHeader.Len() + 14  // SOT(12) + header + SOD(2) + data
		_ = binary.Write(buf, binary.BigEndian, uint32(tilePartLength))
		_ = binary.Write(buf, binary.BigEndian, uint8(0)) // TPsot
		_ = binary.Write(buf, binary.BigEndian, uint8(1)) // TNsot

		if _, err := buf.Write(tileHeader.Bytes()); err != nil {
			return err
		}

		if err := binary.Write(buf, binary.BigEndian, cs.MarkerSOD); err != nil {
			return err
		}

		if _, err := buf.Write(tileBytes); err != nil {
			return err
		}
	}

	return nil
}
