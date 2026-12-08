//go:build amd64 && !purego

package standard

import (
	"math/rand"
	"testing"
)

// The AVX2 colour kernel must round exactly like JPEG reference, so it is checked
// against the scalar conversion rather than against a tolerance.
func TestYCbCrToRGBAVX2MatchesScalar(t *testing.T) {
	if !HasAVX2() {
		t.Skip("AVX2 not available")
	}
	rng := rand.New(rand.NewSource(5))
	for _, width := range []int{8, 16, 64, 21} {
		y := make([]byte, width)
		cb := make([]byte, width)
		cr := make([]byte, width)
		got := make([]byte, 3*width)
		want := make([]byte, 3*width)
		for iter := 0; iter < 400; iter++ {
			for i := 0; i < width; i++ {
				y[i] = byte(rng.Intn(256))
				cb[i] = byte(rng.Intn(256))
				cr[i] = byte(rng.Intn(256))
			}
			YCbCrToRGB(y, cb, cr, got)
			for x := 0; x < width; x++ {
				YCbCrPixel(want[3*x:], y[x], cb[x], cr[x])
			}
			for i := range want {
				if want[i] != got[i] {
					t.Fatalf("width %d iter %d: byte %d got %d want %d", width, iter, i, got[i], want[i])
				}
			}
		}
	}
}
