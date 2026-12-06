package dwt97quad_test

import (
	"math"
	"math/rand/v2"
	"testing"

	"github.com/cocosip/go-dicom-codecs/jpeg2000/internal/dwt97quad"
	"github.com/cocosip/go-dicom-codecs/jpeg2000/internal/wavelet"
	"github.com/cocosip/go-dicom-codecs/jpeg2000/internal/waveletcol"
)

// fill97 builds one test plane. The extreme fills stay inside the range where
// four lifting steps cannot overflow, so the quad and scalar paths see the same
// finite intermediate values; the subnormal fill still covers zero, tiny and
// denormal samples.
func fill97(name string, rng *rand.Rand, n int) []float32 {
	data := make([]float32, n)
	switch name {
	case fillRandom:
		for i := range data {
			data[i] = (rng.Float32()*2 - 1) * 1e6
		}
	case fillLarge:
		for i := range data {
			data[i] = (rng.Float32()*2 - 1) * 1e30
		}
	case fillHuge:
		v := float32(math.MaxFloat32 / 64)
		for i := range data {
			data[i] = v
			if i&1 != 0 {
				data[i] = -v
			}
		}
	case fillSubnormal:
		for i := range data {
			data[i] = math.Float32frombits(uint32(rng.IntN(1 << 20)))
		}
	case fillPattern:
		v := float32(math.MaxFloat32 / 64)
		for i := range data {
			switch i % 5 {
			case 0:
				data[i] = 0
			case 1:
				data[i] = 1
			case 2:
				data[i] = -1
			case 3:
				data[i] = v
			default:
				data[i] = -v
			}
		}
	}
	return data
}

func sameBits(t *testing.T, got, want []float32, context string) {
	t.Helper()
	for i := range want {
		if math.Float32bits(got[i]) != math.Float32bits(want[i]) {
			t.Fatalf("%s: sample %d = %08x, want %08x", context, i,
				math.Float32bits(got[i]), math.Float32bits(want[i]))
		}
	}
}

type engine97 struct {
	name      string
	forward   func([]float32, bool)
	inverse   func([]float32, bool)
	lowScale  float32
	highScale float32
	forward2D func([]float32, int, int, int, bool, bool)
	inverse2D func([]float32, int, int, int, bool, bool)
}

func engines97() []engine97 {
	return []engine97{
		{
			name: "ht",
			forward: func(data []float32, even bool) {
				wavelet.Forward97_1DFloat32WithParity(data, even, wavelet.OpenJPH97)
			},
			inverse: func(data []float32, even bool) {
				wavelet.Inverse97_1DFloat32WithParity(data, even, wavelet.OpenJPH97)
			},
			lowScale:  float32(wavelet.K97),
			highScale: wavelet.OpenJPH97.HighScale,
			forward2D: func(data []float32, width, height, stride int, evenRow, evenCol bool) {
				wavelet.Forward97_2DFloat32WithParity(data, width, height, stride, evenRow, evenCol, wavelet.OpenJPH97)
			},
			inverse2D: func(data []float32, width, height, stride int, evenRow, evenCol bool) {
				wavelet.Inverse97_2DFloat32WithParity(data, width, height, stride, evenRow, evenCol, wavelet.OpenJPH97)
			},
		},
		{
			name: "classic",
			forward: func(data []float32, even bool) {
				wavelet.Forward97_1DFloat32WithParity(data, even, wavelet.OpenJPEG97)
			},
			inverse: func(data []float32, even bool) {
				wavelet.Inverse97_1DFloat32WithParity(data, even, wavelet.OpenJPEG97)
			},
			lowScale:  float32(wavelet.K97),
			highScale: wavelet.OpenJPEG97.HighScale,
			forward2D: func(data []float32, width, height, stride int, evenRow, evenCol bool) {
				wavelet.Forward97_2DFloat32WithParity(data, width, height, stride, evenRow, evenCol, wavelet.OpenJPEG97)
			},
			inverse2D: func(data []float32, width, height, stride int, evenRow, evenCol bool) {
				wavelet.Inverse97_2DFloat32WithParity(data, width, height, stride, evenRow, evenCol, wavelet.OpenJPEG97)
			},
		},
	}
}

// scalarInverseColumns applies the scalar inverse line transform down each
// column of a row-major plane, the shape the column gather feeds the quad path.
func scalarInverseColumns(data []float32, width, height int, line func([]float32, bool)) {
	tmp := make([]float32, height)
	for x := 0; x < width; x++ {
		for y := 0; y < height; y++ {
			tmp[y] = data[y*width+x]
		}
		line(tmp, true)
		for y := 0; y < height; y++ {
			data[y*width+x] = tmp[y]
		}
	}
}

func scalarForwardColumns(data []float32, width, height int, line func([]float32, bool)) {
	tmp := make([]float32, height)
	for x := 0; x < width; x++ {
		for y := 0; y < height; y++ {
			tmp[y] = data[y*width+x]
		}
		line(tmp, true)
		for y := 0; y < height; y++ {
			data[y*width+x] = tmp[y]
		}
	}
}

// TestInverse97QuadsMatchScalar pins both engines' four-lane inverse kernel and
// the float32 quad gather against their scalar line transforms. Every sample of
// every width and height must keep its exact bit pattern, including the odd
// heights, the trailing columns of a group that fill fewer than four lanes, and
// the extreme magnitudes whose lane arithmetic must round like the scalar code.
func TestInverse97QuadsMatchScalar(t *testing.T) {
	rng := rand.New(rand.NewPCG(97, 11))
	fills := []string{fillRandom, fillLarge, fillHuge, fillSubnormal, fillPattern}
	widths := []int{1, 2, 3, 4, 5, 7, 8, 17, 18}
	for _, eng := range engines97() {
		for _, fill := range fills {
			for _, width := range widths {
				for height := 2; height <= 40; height++ {
					src := fill97(fill, rng, width*height)
					want := append([]float32(nil), src...)
					got := append([]float32(nil), src...)
					scalarInverseColumns(want, width, height, eng.inverse)
					waveletcol.ForColumnQuads(got, width, height, width,
						func(block, out []float32, quads, height int) {
							dwt97quad.Inverse97Quads(block, out, quads, height, eng.lowScale, eng.highScale)
						})
					sameBits(t, got, want, eng.name+" inverse fill "+fill)
				}
			}
		}
	}
}

// TestForward97QuadsMatchScalar pins both engines' four-lane forward kernel and
// the float32 quad gather against their scalar line transforms, including the
// deinterleaved [L | H] output order.
func TestForward97QuadsMatchScalar(t *testing.T) {
	rng := rand.New(rand.NewPCG(97, 12))
	fills := []string{fillRandom, fillLarge, fillHuge, fillSubnormal, fillPattern}
	widths := []int{1, 2, 3, 4, 5, 7, 8, 17, 18}
	for _, eng := range engines97() {
		for _, fill := range fills {
			for _, width := range widths {
				for height := 2; height <= 40; height++ {
					src := fill97(fill, rng, width*height)
					want := append([]float32(nil), src...)
					got := append([]float32(nil), src...)
					scalarForwardColumns(want, width, height, eng.forward)
					waveletcol.ForColumnQuads(got, width, height, width,
						func(block, out []float32, quads, height int) {
							dwt97quad.Forward97Quads(block, out, quads, height)
						})
					sameBits(t, got, want, eng.name+" forward fill "+fill)
				}
			}
		}
	}
}

// TestInverse97OctsMatchScalar pins both engines' eight-lane inverse kernel and
// the float32 oct gather against their scalar line transforms. Every sample of
// every width and height must keep its exact bit pattern, including the odd
// heights, the trailing columns of a group that fill fewer than eight lanes,
// the second oct of a group, and the extreme magnitudes whose lane arithmetic
// must round like the scalar code.
func TestInverse97OctsMatchScalar(t *testing.T) {
	rng := rand.New(rand.NewPCG(97, 21))
	fills := []string{fillRandom, fillLarge, fillHuge, fillSubnormal, fillPattern}
	widths := []int{1, 2, 3, 4, 5, 6, 7, 8, 9, 15, 16, 17, 18, 23, 24}
	for _, eng := range engines97() {
		for _, fill := range fills {
			for _, width := range widths {
				for height := 2; height <= 40; height++ {
					src := fill97(fill, rng, width*height)
					want := append([]float32(nil), src...)
					got := append([]float32(nil), src...)
					scalarInverseColumns(want, width, height, eng.inverse)
					waveletcol.ForColumnOcts(got, width, height, width,
						func(block, out []float32, octs, height int) {
							dwt97quad.Inverse97Octs(block, out, octs, height, eng.lowScale, eng.highScale)
						})
					sameBits(t, got, want, eng.name+" inverse oct fill "+fill)
				}
			}
		}
	}
}

// TestForward97OctsMatchScalar pins both engines' eight-lane forward kernel and
// the float32 oct gather against their scalar line transforms, including the
// deinterleaved [L | H] output order.
func TestForward97OctsMatchScalar(t *testing.T) {
	rng := rand.New(rand.NewPCG(97, 22))
	fills := []string{fillRandom, fillLarge, fillHuge, fillSubnormal, fillPattern}
	widths := []int{1, 2, 3, 4, 5, 6, 7, 8, 9, 15, 16, 17, 18, 23, 24, 31, 32, 33}
	for _, eng := range engines97() {
		for _, fill := range fills {
			for _, width := range widths {
				for height := 2; height <= 40; height++ {
					src := fill97(fill, rng, width*height)
					want := append([]float32(nil), src...)
					got := append([]float32(nil), src...)
					scalarForwardColumns(want, width, height, eng.forward)
					waveletcol.ForColumnOcts(got, width, height, width,
						func(block, out []float32, octs, height int) {
							dwt97quad.Forward97Octs(block, out, octs, height)
						})
					sameBits(t, got, want, eng.name+" forward oct fill "+fill)

					// The fused driver lifts the octs in place and writes the
					// scaled coefficients straight into the image rows.
					fused := append([]float32(nil), src...)
					waveletcol.ForColumnOctsDst(fused, width, height, width,
						func(block, spare []float32, octs, height int, dst []float32, dstStride, dstOcts int) {
							dwt97quad.Forward97OctsDst(block, spare, octs, height, dst, dstStride, dstOcts)
						})
					sameBits(t, fused, want, eng.name+" fused forward oct fill "+fill)
				}
			}
		}
	}
}

// referenceInverse97 runs the scalar rows pass and then the scalar columns pass,
// which is the order both engines' float32 2D inverse uses.
func referenceInverse97(data []float32, width, height int, line func([]float32, bool)) {
	for y := 0; y < height; y++ {
		line(data[y*width:y*width+width], true)
	}
	scalarInverseColumns(data, width, height, line)
}

// referenceForward97 runs the scalar columns pass and then the scalar rows pass,
// which is the order both engines' float32 2D forward uses.
func referenceForward97(data []float32, width, height int, line func([]float32, bool)) {
	scalarForwardColumns(data, width, height, line)
	for y := 0; y < height; y++ {
		line(data[y*width:y*width+width], true)
	}
}

// TestTwoD97MatchesScalarReference checks the engine wiring end to end: the
// float32 2D entry points must match an independent scalar reference that runs
// the same rows-then-columns (or columns-then-rows) order. This is what catches
// a quad path wired into the wrong pass or with the wrong parity.
func TestTwoD97MatchesScalarReference(t *testing.T) {
	rng := rand.New(rand.NewPCG(97, 13))
	widths := []int{1, 2, 3, 4, 5, 8, 16, 17}
	heights := []int{2, 3, 4, 5, 7, 16, 17}
	for _, eng := range engines97() {
		for _, fill := range []string{fillRandom, fillLarge, fillHuge} {
			for _, width := range widths {
				for _, height := range heights {
					src := fill97(fill, rng, width*height)

					want := append([]float32(nil), src...)
					got := append([]float32(nil), src...)
					referenceForward97(want, width, height, eng.forward)
					eng.forward2D(got, width, height, width, true, true)
					sameBits(t, got, want, eng.name+" 2D forward fill "+fill)

					want = append([]float32(nil), src...)
					got = append([]float32(nil), src...)
					referenceInverse97(want, width, height, eng.inverse)
					eng.inverse2D(got, width, height, width, true, true)
					sameBits(t, got, want, eng.name+" 2D inverse fill "+fill)
				}
			}
		}
	}
}

// Fill names select the sample distributions the differential tests sweep.
const (
	fillRandom    = "random"
	fillLarge     = "large"
	fillHuge      = "huge"
	fillSubnormal = "subnormal"
	fillPattern   = "pattern"
)
