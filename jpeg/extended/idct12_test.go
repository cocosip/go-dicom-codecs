package extended

import (
	"math"
	"math/rand"
	"testing"

	"github.com/cocosip/go-dicom-codecs/jpeg/standard"
)

func slowIDCT12(coef *[64]int32) [64]float64 {
	var cos [8][8]float64
	for frequency := 0; frequency < 8; frequency++ {
		for sample := 0; sample < 8; sample++ {
			cos[frequency][sample] = math.Cos(float64((2*sample+1)*frequency) * math.Pi / 16)
		}
	}
	var out [64]float64
	for y := 0; y < 8; y++ {
		for x := 0; x < 8; x++ {
			sum := 0.0
			for v := 0; v < 8; v++ {
				for u := 0; u < 8; u++ {
					scale := 1.0
					if u == 0 {
						scale /= math.Sqrt2
					}
					if v == 0 {
						scale /= math.Sqrt2
					}
					sum += scale * float64(coef[v*8+u]) * cos[u][x] * cos[v][y]
				}
			}
			out[y*8+x] = math.Round(sum/4 + 2048)
		}
	}
	return out
}

// The integer transform is the JPEG reference's islow, so a block can be a few counts away
// from the exact float transform; that is far below the quantization step of a
// 12-bit lossy JPEG, and the conformance fixtures pin the byte-exact result.
func TestIDCT12MatchesSlow(t *testing.T) {
	rng := rand.New(rand.NewSource(4))
	var coef [64]int32
	var got [64]uint16
	maxDiff := 0.0
	for n := 0; n < 100; n++ {
		for i := range coef {
			coef[i] = 0
			if rng.Intn(2) == 0 {
				coef[i] = int32(rng.Intn(8193) - 4096)
			}
		}
		want := slowIDCT12(&coef)
		standard.IDCT12(coef[:], got[:], 8)
		for i := range want {
			clamped := math.Min(math.Max(want[i], 0), 4095)
			d := math.Abs(clamped - float64(got[i]))
			if d > maxDiff {
				maxDiff = d
			}
		}
	}
	if maxDiff > 10 {
		t.Fatalf("max diff = %f, want <= 10", maxDiff)
	}
	t.Logf("max diff = %f", maxDiff)
}
