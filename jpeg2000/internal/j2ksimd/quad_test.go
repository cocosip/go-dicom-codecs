package j2ksimd

import "testing"

// GatherQuads and ScatterQuads replaced the per-quad CopyQuad calls of the
// column transform. They have to move the same samples between the image strip
// and the quad-major block for every quad count, height and stride.

func quadPlane(height, stride int) []int32 {
	plane := make([]int32, height*stride)
	state := uint32(0xC0FFEE)
	for i := range plane {
		state = state*1664525 + 1013904223
		plane[i] = int32(state >> 3)
	}
	return plane
}

func refGather(dst, src []int32, srcStride, quads, height int) {
	for y := 0; y < height; y++ {
		for q := 0; q < quads; q++ {
			at := q*4*height + y*4
			copy(dst[at:at+4], src[y*srcStride+q*4:y*srcStride+q*4+4])
		}
	}
}

func refScatter(dst []int32, dstStride int, src []int32, quads, height int) {
	for y := 0; y < height; y++ {
		for q := 0; q < quads; q++ {
			at := q*4*height + y*4
			copy(dst[y*dstStride+q*4:y*dstStride+q*4+4], src[at:at+4])
		}
	}
}

func TestGatherQuadsMatchesPerQuadCopy(t *testing.T) {
	for _, quads := range []int{1, 2, 3, 4, 5, 8} {
		for _, height := range []int{1, 2, 3, 5, 16, 17} {
			for _, extra := range []int{0, 3, 16} {
				stride := quads*4 + extra
				src := quadPlane(height, stride+2)
				src = src[2:] // a non-zero base exercises the offset arithmetic
				want := make([]int32, quads*4*height)
				refGather(want, src, stride, quads, height)
				got := make([]int32, quads*4*height)
				GatherQuads(got, src, stride, quads, height)
				for i := range want {
					if got[i] != want[i] {
						t.Fatalf("quads=%d height=%d stride=%d: sample %d = %d, want %d",
							quads, height, stride, i, got[i], want[i])
					}
				}
			}
		}
	}
}

func TestScatterQuadsMatchesPerQuadCopy(t *testing.T) {
	for _, quads := range []int{1, 2, 3, 4, 5, 8} {
		for _, height := range []int{1, 2, 3, 5, 16, 17} {
			for _, extra := range []int{0, 3, 16} {
				stride := quads*4 + extra
				block := quadPlane(1, quads*4*height)
				want := make([]int32, height*stride)
				refScatter(want, stride, block, quads, height)
				got := make([]int32, height*stride)
				ScatterQuads(got, stride, block, quads, height)
				for i := range want {
					if got[i] != want[i] {
						t.Fatalf("quads=%d height=%d stride=%d: sample %d = %d, want %d",
							quads, height, stride, i, got[i], want[i])
					}
				}
			}
		}
	}
}
