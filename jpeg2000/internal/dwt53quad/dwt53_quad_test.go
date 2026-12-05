package dwt53quad_test

import (
	"math"
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/cocosip/go-dicom-codecs/jpeg2000/internal/dwt53quad"
	"github.com/cocosip/go-dicom-codecs/jpeg2000/internal/ht/wavelet"
	"github.com/cocosip/go-dicom-codecs/jpeg2000/internal/waveletcol"
)

// TestInverse53Cas0QuadsMatchScalar pins the four-lane cas0 kernel and the quad
// gather against the scalar line transform of the HT engine, which the classic
// engine copies: the reconstructed columns must be bit-identical for every
// height, including the odd ones and the trailing columns of a group that fill
// fewer than four lanes. The extreme fills check that the lane arithmetic wraps
// like the scalar code.
func TestInverse53Cas0QuadsMatchScalar(t *testing.T) {
	rng := rand.New(rand.NewPCG(11, 3))
	fills := []func(int) int32{
		func(int) int32 { return int32(rng.IntN(1<<20)) - (1 << 19) },
		func(int) int32 { return math.MaxInt32 },
		func(int) int32 { return math.MinInt32 },
		func(i int) int32 { return int32(i * 715827883) },
	}
	for fi, fill := range fills {
		for _, width := range []int{1, 2, 3, 4, 5, 17, 18} {
			for height := 2; height <= 40; height++ {
				data := make([]int32, width*height)
				for i := range data {
					data[i] = fill(i)
				}
				want := slices.Clone(data)
				got := slices.Clone(data)
				line := make([]int32, height)
				for x := 0; x < width; x++ {
					for y := 0; y < height; y++ {
						line[y] = want[y*width+x]
					}
					wavelet.Inverse53_1D(line)
					for y := 0; y < height; y++ {
						want[y*width+x] = line[y]
					}
				}
				waveletcol.ForColumnQuads(got, width, height, width, dwt53quad.Inverse53Cas0Quads)
				if !slices.Equal(got, want) {
					t.Fatalf("fill %d width %d height %d: quad kernel diverges from scalar", fi, width, height)
				}
			}
		}
	}
}

// TestForward53Cas0QuadsMatchScalar pins the four-lane cas0 forward kernel and
// the quad gather against the scalar forward line transform of the HT engine,
// which the classic engine copies: every column must be bit-identical for every
// height, including the odd ones and the trailing columns of a group that fill
// fewer than four lanes. The extreme fills check that the lane arithmetic wraps
// like the scalar code.
func TestForward53Cas0QuadsMatchScalar(t *testing.T) {
	rng := rand.New(rand.NewPCG(11, 3))
	fills := []func(int) int32{
		func(int) int32 { return int32(rng.IntN(1<<20)) - (1 << 19) },
		func(int) int32 { return math.MaxInt32 },
		func(int) int32 { return math.MinInt32 },
		func(i int) int32 { return int32(i * 715827883) },
	}
	for fi, fill := range fills {
		for width := 1; width <= 18; width++ {
			for height := 2; height <= 40; height++ {
				data := make([]int32, width*height)
				for i := range data {
					data[i] = fill(i)
				}
				want := slices.Clone(data)
				got := slices.Clone(data)
				line := make([]int32, height)
				for x := 0; x < width; x++ {
					for y := 0; y < height; y++ {
						line[y] = want[y*width+x]
					}
					wavelet.Forward53_1D(line)
					for y := 0; y < height; y++ {
						want[y*width+x] = line[y]
					}
				}
				waveletcol.ForColumnQuads(got, width, height, width, dwt53quad.Forward53Cas0Quads)
				if !slices.Equal(got, want) {
					t.Fatalf("fill %d width %d height %d: forward quad kernel diverges from scalar", fi, width, height)
				}
			}
		}
	}
}
