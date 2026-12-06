package j2ksimd_test

import (
	"math"
	"math/rand/v2"
	"runtime"
	"slices"
	"testing"

	"github.com/cocosip/go-dicom-codecs/jpeg2000/internal/j2ksimd"
	"github.com/cocosip/go-dicom-codecs/jpeg2000/internal/wavelet"
)

// TestForward53Cas0RowMatchesScalar pins the within-row cas0 kernel against the
// scalar line transform: every width, including the two-sample row, the ragged
// vector tail of each pass, and the mirrored ends must be bit-identical. The
// extreme and range-spanning fills check that the lane arithmetic wraps and
// shifts like the scalar code, which is what keeps the codestream unchanged.
func TestForward53Cas0RowMatchesScalar(t *testing.T) {
	if runtime.GOARCH == "amd64" && !j2ksimd.HasAVX2() {
		t.Skip("the row kernel needs AVX2")
	}
	rng := rand.New(rand.NewPCG(7, 11))
	fills := []func(int) int32{
		func(int) int32 { return int32(rng.IntN(1<<20)) - (1 << 19) },
		func(int) int32 { return 0 },
		func(int) int32 { return math.MaxInt32 },
		func(int) int32 { return math.MinInt32 },
		func(i int) int32 { return int32(i * 715827883) },
		func(i int) int32 { return int32(i&1)*math.MinInt32 + int32(i) - 32 },
	}
	for fi, fill := range fills {
		widths := make([]int, 0, 129)
		for width := 2; width <= 130; width++ {
			widths = append(widths, width)
		}
		widths = append(widths, 255, 256, 257)
		for _, width := range widths {
			data := make([]int32, width)
			for i := range data {
				data[i] = fill(i)
			}
			want := slices.Clone(data)
			wavelet.Forward53_1D(want)

			got := slices.Clone(data)
			tmp := make([]int32, width)
			j2ksimd.Forward53Cas0Row(got, tmp)
			if !slices.Equal(got, want) {
				t.Fatalf("fill %d width %d: row kernel diverges from scalar\ngot  %v\nwant %v", fi, width, got, want)
			}
		}
	}
}
