//go:build amd64 && !purego

package extended

import (
	"encoding/binary"
	"math/rand"
	"testing"
)

// scalarIDCT12 produces the reference bytes for one interior block.
func scalarIDCT12(coef []int32) []byte {
	var block [64]int32
	idct12Block(coef, &block)
	out := make([]byte, 128)
	for i := 0; i < 64; i++ {
		binary.LittleEndian.PutUint16(out[i*2:], uint16(min(max(block[i], 0), 4095)))
	}
	return out
}

func requireIDCT12Match(t *testing.T, coef []int32) {
	t.Helper()
	want := scalarIDCT12(coef)
	got := make([]byte, 128)
	idct12AVX2(coef, got, 0, 16)
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("byte=%d: got %d, want %d", i, got[i], want[i])
		}
	}
}

func TestIDCT12AVX2MatchesScalar(t *testing.T) {
	if !idct12AVX2Available() {
		t.Skip("AVX2 not available")
	}
	rng := rand.New(rand.NewSource(11))
	coef := make([]int32, 64)
	for iter := 0; iter < 500; iter++ {
		for i := range coef {
			coef[i] = int32(rng.Intn(40001) - 20000)
		}
		requireIDCT12Match(t, coef)
	}
}

// TestIDCT12AVX2RealisticBlocks feeds the kernel coefficients produced by the
// 12-bit encoder DCT, covering flat, ramp, noisy, and saturated source blocks.
func TestIDCT12AVX2RealisticBlocks(t *testing.T) {
	if !idct12AVX2Available() {
		t.Skip("AVX2 not available")
	}
	rng := rand.New(rand.NewSource(5))
	for iter := 0; iter < 3000; iter++ {
		var samples [64]int32
		mode := iter % 4
		offset := rng.Intn(4096)
		scale := 1 + rng.Intn(2048)
		for i := range samples {
			var v int
			switch mode {
			case 0: // flat with dither
				v = offset + rng.Intn(3) - 1
			case 1: // smooth ramp
				v = offset + (i%8)*scale/8 + (i/8)*scale/8
			case 2: // random noise
				v = rng.Intn(4096)
			case 3: // saturated checkerboard
				if rng.Intn(2) == 0 {
					v = 0
				} else {
					v = 4095
				}
			}
			samples[i] = int32(max(min(v, 4095), 0) - 2048)
		}
		coef := samples[:]
		sequential12DCTISlow((*[64]int32)(coef))
		requireIDCT12Match(t, coef)
	}
}
