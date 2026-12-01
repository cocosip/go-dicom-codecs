package lossless

import (
	"bytes"
	"encoding/binary"
	"math/bits"

	"github.com/cocosip/go-dicom-codecs/jpeg/standard"
)

// computeDiffs returns the prediction difference of every sample in the same
// interleaved order as pixelData, together with the histogram of the difference
// categories that the optimal Huffman table is built from. Storing the
// differences once keeps the predictor work out of the entropy pass.
func (enc *Encoder) computeDiffs(pixelData []byte) ([]int16, [256]uint64) {
	diffs := make([]int16, enc.width*enc.height*enc.components)
	var frequencies [256]uint64
	defaultVal := 1 << uint(enc.precision-1)

	if enc.precision <= 8 {
		enc.diffRows8(pixelData, diffs, &frequencies, defaultVal)
	} else {
		enc.diffRows16(pixelData, diffs, &frequencies, defaultVal)
	}

	return diffs, frequencies
}

// recordDiff stores one prediction difference and counts its category.
func recordDiff(diffs []int16, frequencies *[256]uint64, i, sample, predicted int) {
	d := int16(sample - predicted)
	diffs[i] = d
	x := int(d)
	sign := x >> 63
	frequencies[bits.Len(uint((x^sign)-sign))]++
}

// diffRows8 fills diffs from 8-bit (or narrower) interleaved samples.
func (enc *Encoder) diffRows8(src []byte, diffs []int16, frequencies *[256]uint64, defaultVal int) {
	width, height, components := enc.width, enc.height, enc.components
	predictor := enc.predictor
	rowBytes := width * components

	// First row: only the left neighbor exists.
	var left [3]int
	for col := 0; col < width; col++ {
		base := col * components
		for comp := 0; comp < components; comp++ {
			i := base + comp
			sample := int(src[i])
			predicted := defaultVal
			if col > 0 {
				predicted = Predictor(predictor, left[comp], defaultVal, defaultVal)
			}
			recordDiff(diffs, frequencies, i, sample, predicted)
			left[comp] = sample
		}
	}

	for row := 1; row < height; row++ {
		rowStart := row * rowBytes
		upStart := rowStart - rowBytes
		// First column: there is no left neighbor; predictor 1 falls back to
		// the sample above, matching the historical encoder.
		var upLeft [3]int
		for comp := 0; comp < components; comp++ {
			i := rowStart + comp
			sample := int(src[i])
			above := int(src[upStart+comp])
			ra := defaultVal
			if predictor == 1 {
				ra = above
			}
			recordDiff(diffs, frequencies, i, sample, Predictor(predictor, ra, above, defaultVal))
			left[comp] = sample
			upLeft[comp] = above
		}
		for col := 1; col < width; col++ {
			base := rowStart + col*components
			upBase := base - rowBytes
			for comp := 0; comp < components; comp++ {
				i := base + comp
				sample := int(src[i])
				above := int(src[upBase+comp])
				recordDiff(diffs, frequencies, i, sample, Predictor(predictor, left[comp], above, upLeft[comp]))
				left[comp] = sample
				upLeft[comp] = above
			}
		}
	}
}

// diffRows16 fills diffs from little-endian 16-bit interleaved samples.
func (enc *Encoder) diffRows16(src []byte, diffs []int16, frequencies *[256]uint64, defaultVal int) {
	width, height, components := enc.width, enc.height, enc.components
	predictor := enc.predictor
	rowSamples := width * components

	// First row: only the left neighbor exists.
	var left [3]int
	for col := 0; col < width; col++ {
		base := col * components
		for comp := 0; comp < components; comp++ {
			i := base + comp
			sample := le16(src, i)
			predicted := defaultVal
			if col > 0 {
				predicted = Predictor(predictor, left[comp], defaultVal, defaultVal)
			}
			recordDiff(diffs, frequencies, i, sample, predicted)
			left[comp] = sample
		}
	}

	for row := 1; row < height; row++ {
		rowStart := row * rowSamples
		upStart := rowStart - rowSamples
		// First column: there is no left neighbor; predictor 1 falls back to
		// the sample above, matching the historical encoder.
		var upLeft [3]int
		for comp := 0; comp < components; comp++ {
			i := rowStart + comp
			sample := le16(src, i)
			above := le16(src, upStart+comp)
			ra := defaultVal
			if predictor == 1 {
				ra = above
			}
			recordDiff(diffs, frequencies, i, sample, Predictor(predictor, ra, above, defaultVal))
			left[comp] = sample
			upLeft[comp] = above
		}
		for col := 1; col < width; col++ {
			base := rowStart + col*components
			upBase := base - rowSamples
			for comp := 0; comp < components; comp++ {
				i := base + comp
				sample := le16(src, i)
				above := le16(src, upBase+comp)
				recordDiff(diffs, frequencies, i, sample, Predictor(predictor, left[comp], above, upLeft[comp]))
				left[comp] = sample
				upLeft[comp] = above
			}
		}
	}
}

func le16(src []byte, i int) int {
	i *= 2
	return int(src[i]) | int(src[i+1])<<8
}

// losslessCode is the Huffman code of one difference category with the
// amplitude bits already shifted into place.
type losslessCode struct {
	code uint32 // Huffman code followed by cat amplitude bits
	mask uint32 // amplitude mask
	bits uint8  // total bits to emit
}

// encodeScan writes the entropy-coded differences. Bits are accumulated in a
// 64-bit register and emitted MSB first, four bytes at a time; JPEG byte
// stuffing is applied afterwards in a single pass.
func (enc *Encoder) encodeScan(writer *standard.Writer, diffs []int16, frequencies [256]uint64) error {
	var codes [17]losslessCode
	totalBits := 0
	for cat := 0; cat <= 16; cat++ {
		ampBits := cat
		if cat == 0 || cat == 16 {
			// Category 0 has no amplitude; category 16 (-32768) is coded by
			// its Huffman code alone.
			ampBits = 0
		}
		code := enc.dcCodes[0][cat]
		mask := uint32(1)<<uint(ampBits) - 1
		codes[cat] = losslessCode{
			code: uint32(code.Code) << uint(ampBits),
			mask: mask,
			bits: uint8(code.Len + ampBits),
		}
		totalBits += int(frequencies[cat]) * (code.Len + ampBits)
	}

	out := make([]byte, (totalBits+7)/8)
	pos := 0
	var acc uint64 // valid bits are the low n bits, oldest first
	n := 0         // valid bits in acc, at most 32 between samples
	for _, d16 := range diffs {
		d := int(d16)
		sign := d >> 63
		t := &codes[bits.Len(uint((d^sign)-sign))]
		amp := uint32(d + sign)
		// A category never needs more than 31 bits, so the shift stays in range.
		acc = acc<<(uint(t.bits)&63) | uint64(t.code|amp&t.mask)
		n += int(t.bits)
		if n > 32 {
			binary.BigEndian.PutUint32(out[pos:], uint32(acc>>(uint(n-32)&63)))
			pos += 4
			n -= 32
		}
	}
	// Pad the tail with 1s, as libjpeg does, then emit what is left.
	if rest := n & 7; rest != 0 {
		acc = acc<<(8-rest) | (1<<(8-rest) - 1)
		n += 8 - rest
	}
	for n > 0 {
		out[pos] = byte(acc >> uint(n-8))
		pos++
		n -= 8
	}

	return writer.WriteBytes(stuffBytes(out[:pos]))
}

// stuffBytes inserts the JPEG 0x00 escape after every 0xFF byte.
func stuffBytes(raw []byte) []byte {
	first := bytes.IndexByte(raw, 0xFF)
	if first < 0 {
		return raw
	}
	out := make([]byte, 0, len(raw)+len(raw)/16+16)
	start := 0
	for first >= 0 {
		end := start + first + 1
		out = append(out, raw[start:end]...)
		out = append(out, 0x00)
		start = end
		first = bytes.IndexByte(raw[start:], 0xFF)
	}
	return append(out, raw[start:]...)
}
