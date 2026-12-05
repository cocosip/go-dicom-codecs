package j2ksimd

import (
	"math"
	"testing"
)

// The packers were previously written as one scalar loop per plane and layout
// in the decoder. These tests pin the assembly kernels (or the pure Go
// fallbacks) to the same arithmetic: add the DC level shift, clamp into the
// sample range, then keep the low byte or two bytes.

type packRange struct {
	add, lo, hi, mask int32
}

func packRanges() []packRange {
	return []packRange{
		{add: 0, lo: -128, hi: 127, mask: 0xFF},       // 8-bit signed
		{add: 128, lo: 0, hi: 255, mask: 0xFF},        // 8-bit unsigned
		{add: 0, lo: -32768, hi: 32767, mask: 0xFFFF}, // 16-bit signed
		{add: 32768, lo: 0, hi: 65535, mask: 0xFFFF},  // 16-bit unsigned
		{add: 0, lo: -2048, hi: 2047, mask: 0xFFF},    // 12-bit signed
		{add: 2048, lo: 0, hi: 4095, mask: 0xFFF},     // 12-bit unsigned
		{add: 1, lo: -128, hi: 127, mask: 0xFF},       // an odd shift still goes through
		{add: -7, lo: -100, hi: 300, mask: 0xFF},      // and so does a negative one
	}
}

func refPack(v, add, lo, hi int32) int32 {
	v += add
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// packSource fills a plane with the clamp boundaries, the int32 extremes and a
// spread of ordinary values so every iteration of a kernel contains both
// saturated and untouched lanes.
func packSource(n int, r packRange) []int32 {
	src := make([]int32, n)
	state := uint32(0x9E3779B9)
	for i := range src {
		switch i % 13 {
		case 0:
			src[i] = math.MinInt32
		case 1:
			src[i] = math.MaxInt32
		case 2:
			src[i] = r.lo
		case 3:
			src[i] = r.hi
		case 4:
			src[i] = r.lo - 1
		case 5:
			src[i] = r.hi + 1
		case 6:
			src[i] = -1
		case 7:
			src[i] = 0
		case 8:
			src[i] = r.add
		default:
			state = state*1664525 + 1013904223
			src[i] = int32(state >> 8)
		}
	}
	return src
}

func packWidths() []int {
	return []int{
		0, 4, 8, 12, 16, 20, 24, 28, 32, 36, 40, 44, 48, 52, 56, 60, 64,
		68, 72, 100, 128, 132, 256, 260, 512, 516, 1024, 1028,
	}
}

func TestConvertU8MatchesScalar(t *testing.T) {
	for _, r := range packRanges() {
		for _, width := range packWidths() {
			src := packSource(width, r)
			dst := make([]byte, width)
			ConvertU8(dst, src, r.add, r.lo, r.hi)
			for i := 0; i < width&^3; i++ {
				want := byte(refPack(src[i], r.add, r.lo, r.hi))
				if dst[i] != want {
					t.Fatalf("range %+v width %d: byte %d = %d, want %d", r, width, i, dst[i], want)
				}
			}
			for i := width &^ 3; i < width; i++ {
				if dst[i] != 0 {
					t.Fatalf("range %+v width %d: tail byte %d = %d, want untouched", r, width, i, dst[i])
				}
			}
		}
	}
}

func TestConvertU16MatchesScalar(t *testing.T) {
	for _, r := range packRanges() {
		for _, width := range packWidths() {
			src := packSource(width, r)
			dst := make([]byte, 2*width)
			ConvertU16(dst, src, r.add, r.lo, r.hi, r.mask)
			for i := 0; i < width&^3; i++ {
				v := refPack(src[i], r.add, r.lo, r.hi) & r.mask
				if dst[2*i] != byte(v) || dst[2*i+1] != byte(v>>8) {
					t.Fatalf("range %+v width %d: sample %d = %02x %02x, want %04x",
						r, width, i, dst[2*i], dst[2*i+1], uint16(v))
				}
			}
			for i := width &^ 3; i < width; i++ {
				if dst[2*i] != 0 || dst[2*i+1] != 0 {
					t.Fatalf("range %+v width %d: tail sample %d = %02x %02x, want untouched",
						r, width, i, dst[2*i], dst[2*i+1])
				}
			}
		}
	}
}

func TestInterleaveU8x3MatchesScalar(t *testing.T) {
	for _, r := range packRanges() {
		for _, width := range packWidths() {
			planes := [3][]int32{packSource(width, r), packSource(width, r), packSource(width, r)}
			dst := make([]byte, 3*width)
			InterleaveU8x3(dst, planes[0], planes[1], planes[2], r.add, r.lo, r.hi)
			for i := 0; i < width&^3; i++ {
				for c := 0; c < 3; c++ {
					want := byte(refPack(planes[c][i], r.add, r.lo, r.hi))
					if dst[3*i+c] != want {
						t.Fatalf("range %+v width %d: pixel %d component %d = %d, want %d",
							r, width, i, c, dst[3*i+c], want)
					}
				}
			}
			for i := 3 * (width &^ 3); i < len(dst); i++ {
				if dst[i] != 0 {
					t.Fatalf("range %+v width %d: tail byte %d = %d, want untouched", r, width, i, dst[i])
				}
			}
		}
	}
}

func TestInterleaveU8x4MatchesScalar(t *testing.T) {
	for _, r := range packRanges() {
		for _, width := range packWidths() {
			planes := [4][]int32{packSource(width, r), packSource(width, r), packSource(width, r), packSource(width, r)}
			dst := make([]byte, 4*width)
			InterleaveU8x4(dst, planes[0], planes[1], planes[2], planes[3], r.add, r.lo, r.hi)
			for i := 0; i < width&^3; i++ {
				for c := 0; c < 4; c++ {
					want := byte(refPack(planes[c][i], r.add, r.lo, r.hi))
					if dst[4*i+c] != want {
						t.Fatalf("range %+v width %d: pixel %d component %d = %d, want %d",
							r, width, i, c, dst[4*i+c], want)
					}
				}
			}
			for i := 4 * (width &^ 3); i < len(dst); i++ {
				if dst[i] != 0 {
					t.Fatalf("range %+v width %d: tail byte %d = %d, want untouched", r, width, i, dst[i])
				}
			}
		}
	}
}

// refRCT undoes the reversible color transform exactly as the scalar path did.
func refRCT(y, cb, cr int32) (r, g, b int32) {
	g = y - ((cb + cr) >> 2)
	r = cr + g
	b = cb + g
	return
}

func TestInterleaveU8x3RCTMatchesScalar(t *testing.T) {
	for _, r := range packRanges() {
		for _, width := range packWidths() {
			planes := [3][]int32{packSource(width, r), packSource(width, r), packSource(width, r)}
			dst := make([]byte, 3*width)
			InterleaveU8x3RCT(dst, planes[0], planes[1], planes[2], r.add, r.lo, r.hi)
			for i := 0; i < width&^3; i++ {
				rv, gv, bv := refRCT(planes[0][i], planes[1][i], planes[2][i])
				want := [3]byte{
					byte(refPack(rv, r.add, r.lo, r.hi)),
					byte(refPack(gv, r.add, r.lo, r.hi)),
					byte(refPack(bv, r.add, r.lo, r.hi)),
				}
				for c := 0; c < 3; c++ {
					if dst[3*i+c] != want[c] {
						t.Fatalf("range %+v width %d: pixel %d component %d = %d, want %d",
							r, width, i, c, dst[3*i+c], want[c])
					}
				}
			}
			for i := 3 * (width &^ 3); i < len(dst); i++ {
				if dst[i] != 0 {
					t.Fatalf("range %+v width %d: tail byte %d = %d, want untouched", r, width, i, dst[i])
				}
			}
		}
	}
}

func TestInterleaveU16x3MatchesScalar(t *testing.T) {
	for _, r := range packRanges() {
		for _, width := range packWidths() {
			planes := [3][]int32{packSource(width, r), packSource(width, r), packSource(width, r)}
			dst := make([]byte, 6*width)
			InterleaveU16x3(dst, planes[0], planes[1], planes[2], r.add, r.lo, r.hi, r.mask)
			for i := 0; i < width&^3; i++ {
				for c := 0; c < 3; c++ {
					v := refPack(planes[c][i], r.add, r.lo, r.hi) & r.mask
					at := 6*i + 2*c
					if dst[at] != byte(v) || dst[at+1] != byte(v>>8) {
						t.Fatalf("range %+v width %d: pixel %d component %d = %02x %02x, want %04x",
							r, width, i, c, dst[at], dst[at+1], uint16(v))
					}
				}
			}
			for i := 6 * (width &^ 3); i < len(dst); i++ {
				if dst[i] != 0 {
					t.Fatalf("range %+v width %d: tail byte %d = %d, want untouched", r, width, i, dst[i])
				}
			}
		}
	}
}

func TestInterleaveU16x4MatchesScalar(t *testing.T) {
	for _, r := range packRanges() {
		for _, width := range packWidths() {
			planes := [4][]int32{packSource(width, r), packSource(width, r), packSource(width, r), packSource(width, r)}
			dst := make([]byte, 8*width)
			InterleaveU16x4(dst, planes[0], planes[1], planes[2], planes[3], r.add, r.lo, r.hi, r.mask)
			for i := 0; i < width&^3; i++ {
				for c := 0; c < 4; c++ {
					v := refPack(planes[c][i], r.add, r.lo, r.hi) & r.mask
					at := 8*i + 2*c
					if dst[at] != byte(v) || dst[at+1] != byte(v>>8) {
						t.Fatalf("range %+v width %d: pixel %d component %d = %02x %02x, want %04x",
							r, width, i, c, dst[at], dst[at+1], uint16(v))
					}
				}
			}
			for i := 8 * (width &^ 3); i < len(dst); i++ {
				if dst[i] != 0 {
					t.Fatalf("range %+v width %d: tail byte %d = %d, want untouched", r, width, i, dst[i])
				}
			}
		}
	}
}

func TestInterleaveU16x3RCTMatchesScalar(t *testing.T) {
	for _, r := range packRanges() {
		for _, width := range packWidths() {
			planes := [3][]int32{packSource(width, r), packSource(width, r), packSource(width, r)}
			dst := make([]byte, 6*width)
			InterleaveU16x3RCT(dst, planes[0], planes[1], planes[2], r.add, r.lo, r.hi, r.mask)
			for i := 0; i < width&^3; i++ {
				rv, gv, bv := refRCT(planes[0][i], planes[1][i], planes[2][i])
				want := [3]int32{
					refPack(rv, r.add, r.lo, r.hi) & r.mask,
					refPack(gv, r.add, r.lo, r.hi) & r.mask,
					refPack(bv, r.add, r.lo, r.hi) & r.mask,
				}
				for c := 0; c < 3; c++ {
					at := 6*i + 2*c
					if dst[at] != byte(want[c]) || dst[at+1] != byte(want[c]>>8) {
						t.Fatalf("range %+v width %d: pixel %d component %d = %02x %02x, want %04x",
							r, width, i, c, dst[at], dst[at+1], uint16(want[c]))
					}
				}
			}
			for i := 6 * (width &^ 3); i < len(dst); i++ {
				if dst[i] != 0 {
					t.Fatalf("range %+v width %d: tail byte %d = %d, want untouched", r, width, i, dst[i])
				}
			}
		}
	}
}
