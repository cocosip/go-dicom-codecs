package wavelet

import (
	"math"
	"math/rand/v2"
	"strconv"
	"testing"

	"github.com/cocosip/go-dicom-codecs/jpeg2000/internal/j2ksimd"
)

// The within-row kernels must reproduce the scalar line transform bit for bit:
// the byte-frozen encode tests and the decode digests depend on the exact
// float32 rounding sequence, so a one-ulp difference is a failure.

func dwt97TestWidths() []int {
	widths := []int{2, 3, 4, 5, 6, 7, 8, 9, 15, 16, 17, 31, 32, 33, 63, 64, 65}
	for w := 2; w <= 130; w++ {
		widths = append(widths, w)
	}
	widths = append(widths, 127, 128, 129, 130, 131, 191, 192, 193, 255, 256, 257, 511, 512, 513, 1000, 1024)
	return widths
}

type dwt97Fill struct {
	name string
	gen  func(i, width int) float32
}

func dwt97Fills() []dwt97Fill {
	rng := rand.New(rand.NewPCG(97, 0x5eed))
	random := make([]float32, 1024)
	for i := range random {
		random[i] = math.Float32frombits(rng.Uint32())
	}
	return []dwt97Fill{
		{"zeros", func(_, _ int) float32 { return 0 }},
		{"negzero", func(_, _ int) float32 { return float32(math.Copysign(0, -1)) }},
		{"ramp", func(i, w int) float32 { return float32(i) - float32(w)/2 }},
		{"spanner", func(i, w int) float32 {
			v := math.MaxFloat32 / float32(w+2)
			if i%7 < 3 {
				return -v
			}
			return v
		}},
		{"subnormal", func(i, _ int) float32 {
			return math.Float32frombits(uint32(i%16) + 1)
		}},
		{"maxfloat", func(_, _ int) float32 { return math.MaxFloat32 }},
		{"minfloat", func(_, _ int) float32 { return -math.MaxFloat32 }},
		{"tiny", func(_, _ int) float32 { return math.SmallestNonzeroFloat32 }},
		{"randombits", func(i, _ int) float32 { return random[i%len(random)] }},
	}
}

func dwt97Profiles() []struct {
	name string
	p    Profile
} {
	return []struct {
		name string
		p    Profile
	}{
		{"OpenJPEG", OpenJPEG97},
		{"OpenJPH", OpenJPH97},
	}
}

func sameBits(t *testing.T, label string, got, want []float32) {
	t.Helper()
	for i := range want {
		g, w := math.Float32bits(got[i]), math.Float32bits(want[i])
		if g == w {
			continue
		}
		// Two NaNs with different payloads are the same result: which NaN a
		// single-precision add propagates depends on the operand order the
		// compiler picks, and no codec sample is ever a NaN. Every other
		// difference, including an infinity or a subnormal, is a failure.
		if got[i] != got[i] && want[i] != want[i] {
			continue
		}
		t.Fatalf("%s: sample %d = %08x (%v), want %08x (%v)", label, i, g, got[i], w, want[i])
	}
}

func TestForward97Cas0RowMatchesScalar(t *testing.T) {
	fills := dwt97Fills()
	profiles := dwt97Profiles()
	widths := dwt97TestWidths()
	for _, width := range widths {
		for _, fill := range fills {
			src := make([]float32, width)
			for i := range src {
				src[i] = fill.gen(i, width)
			}
			for _, pr := range profiles {
				want := append([]float32(nil), src...)
				scratch := make([]float32, width)
				forward97_1DFloat32(want, scratch, true, pr.p)

				got := append([]float32(nil), src...)
				tmp := make([]float32, width)
				j2ksimd.Forward97Cas0Row(got, tmp)

				sameBits(t, "fwd w="+strconv.Itoa(width)+" fill="+fill.name+" "+pr.name, got, want)
			}
		}
	}
}

func TestInverse97Cas0RowMatchesScalar(t *testing.T) {
	fills := dwt97Fills()
	profiles := dwt97Profiles()
	widths := dwt97TestWidths()
	for _, width := range widths {
		for _, fill := range fills {
			src := make([]float32, width)
			for i := range src {
				src[i] = fill.gen(i, width)
			}
			for _, pr := range profiles {
				want := append([]float32(nil), src...)
				scratch := make([]float32, width)
				inverse97_1D(want, scratch, true, pr.p)

				got := append([]float32(nil), src...)
				tmp := make([]float32, width)
				j2ksimd.Inverse97Cas0Row(got, tmp, float32(K97), pr.p.HighScale)

				sameBits(t, "inv w="+strconv.Itoa(width)+" fill="+fill.name+" "+pr.name, got, want)
			}
		}
	}
}
