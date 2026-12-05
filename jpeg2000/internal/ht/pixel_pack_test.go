package ht

import (
	"math"
	"testing"
)

// The pixel packers used to be scalar loops in this package, and the inverse DC
// level shift was a separate pass over every plane. This reference keeps that
// old arithmetic so the fused, vectorised packers are pinned byte for byte:
// unsigned planes get 2^(bitDepth-1) added, then every sample is clamped into
// the storage range and signed values wrap into two's-complement storage.

func legacySample(v int32, bitDepth int, signed bool) int32 {
	if signed {
		lo := int32(-(1 << (bitDepth - 1)))
		hi := int32((1 << (bitDepth - 1)) - 1)
		if v < lo {
			v = lo
		} else if v > hi {
			v = hi
		}
		if v < 0 {
			v += 1 << bitDepth
		}
		return v
	}
	if v < 0 {
		v = 0
	}
	maxVal := int32((1 << bitDepth) - 1)
	if v > maxVal {
		v = maxVal
	}
	return v
}

func legacyPixelData(d *Decoder) []byte {
	planes := make([][]int32, len(d.data))
	for c := range d.data {
		planes[c] = append([]int32(nil), d.data[c]...)
	}
	if d.fusedRCT && len(planes) == 3 {
		for i := range planes[0] {
			gv := planes[0][i] - ((planes[1][i] + planes[2][i]) >> 2)
			rv := planes[2][i] + gv
			bv := planes[1][i] + gv
			planes[0][i], planes[1][i], planes[2][i] = rv, gv, bv
		}
	}
	if !d.isSigned {
		shift := int32(1) << uint(d.bitDepth-1)
		for c := range planes {
			for i := range planes[c] {
				planes[c][i] += shift
			}
		}
	}

	numPixels := d.width * d.height
	store := func(result []byte, at int, v int32) {
		if d.bitDepth <= 8 {
			result[at] = byte(v)
			return
		}
		result[at] = byte(v)
		result[at+1] = byte(v >> 8)
	}

	if d.components == 1 {
		bytesPerSample := 1
		if d.bitDepth > 8 {
			bytesPerSample = 2
		}
		result := make([]byte, numPixels*bytesPerSample)
		for i := 0; i < numPixels; i++ {
			store(result, i*bytesPerSample, legacySample(planes[0][i], d.bitDepth, d.isSigned))
		}
		return result
	}

	bytesPerSample := 1
	if d.bitDepth > 8 {
		bytesPerSample = 2
	}
	result := make([]byte, numPixels*d.components*bytesPerSample)
	for i := 0; i < numPixels; i++ {
		for c := 0; c < d.components; c++ {
			store(result, (i*d.components+c)*bytesPerSample, legacySample(planes[c][i], d.bitDepth, d.isSigned))
		}
	}
	return result
}

func testPlane(n int, bitDepth int, signed bool) []int32 {
	lo := int32(0)
	hi := int32((1 << bitDepth) - 1)
	if signed {
		lo = int32(-(1 << (bitDepth - 1)))
		hi = int32((1 << (bitDepth - 1)) - 1)
	}
	plane := make([]int32, n)
	state := uint32(0x1234567)
	for i := range plane {
		switch i % 11 {
		case 0:
			plane[i] = math.MinInt32
		case 1:
			plane[i] = math.MaxInt32
		case 2:
			plane[i] = lo
		case 3:
			plane[i] = hi
		case 4:
			plane[i] = lo - 1
		case 5:
			plane[i] = hi + 1
		case 6:
			plane[i] = -1
		case 7:
			plane[i] = 0
		default:
			state = state*1664525 + 1013904223
			plane[i] = int32(state>>10) % (hi + 2)
		}
	}
	return plane
}

func TestPixelPackersMatchLegacyScalar(t *testing.T) {
	widths := []int{1, 2, 3, 4, 5, 6, 7, 8, 9, 11, 15, 16, 17, 23, 31, 32, 33}
	heights := []int{1, 3}
	for _, components := range []int{1, 2, 3, 4, 5} {
		for _, bitDepth := range []int{8, 12, 16} {
			for _, signed := range []bool{false, true} {
				for _, rct := range []bool{false, true} {
					if rct && components != 3 {
						continue
					}
					for _, width := range widths {
						for _, height := range heights {
							d := &Decoder{
								width:      width,
								height:     height,
								components: components,
								bitDepth:   bitDepth,
								isSigned:   signed,
								fusedRCT:   rct,
							}
							d.data = make([][]int32, components)
							for c := range d.data {
								d.data[c] = testPlane(width*height, bitDepth, signed)
							}
							want := legacyPixelData(d)
							got := d.GetPixelData()
							if len(got) != len(want) {
								t.Fatalf("%dx%d components=%d depth=%d signed=%v rct=%v: length %d, want %d",
									width, height, components, bitDepth, signed, rct, len(got), len(want))
							}
							for i := range want {
								if got[i] != want[i] {
									t.Fatalf("%dx%d components=%d depth=%d signed=%v rct=%v: byte %d (pixel %d component %d) = %d, want %d",
										width, height, components, bitDepth, signed, rct, i, i/components, i%components, got[i], want[i])
								}
							}
						}
					}
				}
			}
		}
	}
}
