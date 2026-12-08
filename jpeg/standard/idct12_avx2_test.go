//go:build amd64 && !purego

package standard

import (
	"math/rand"
	"testing"
	"unsafe"
)

// The decoder must reproduce the JPEG reference's 12-bit output byte for byte, so the
// AVX2 kernel is checked against the scalar islow port.
func idct12AVX2(coef *[64]int32, out []uint16, stride int) {
	IDCT12AVX2(coef, (*[64]byte)(unsafe.Pointer(&out[0])), 2*stride)
}

func TestIDCT12AVX2MatchesISlow(t *testing.T) {
	if !HasAVX2() {
		t.Skip("AVX2 not available")
	}
	rng := rand.New(rand.NewSource(3))
	want := make([]uint16, 7*32+8)
	got := make([]uint16, 7*32+8)
	for _, stride := range []int{8, 16, 32} {
		for _, limit := range []int32{1, 16, 512, 4096, 65536} {
			for iter := 0; iter < 200; iter++ {
				var coef [64]int32
				for i := range coef {
					coef[i] = int32(rng.Intn(int(2*limit+1))) - limit
				}
				for i := range want {
					want[i] = 0xAAAA
					got[i] = 0xAAAA
				}
				IDCT12ISlow(coef[:], want, stride)
				idct12AVX2(&coef, got, stride)
				for i := range want {
					if want[i] != got[i] {
						t.Fatalf("stride %d limit %d iter %d: sample %d got %d want %d",
							stride, limit, iter, i, got[i], want[i])
					}
				}
			}
		}
	}
}

func TestIDCT12DispatchMatchesISlow(t *testing.T) {
	rng := rand.New(rand.NewSource(4))
	for iter := 0; iter < 100; iter++ {
		var coef [64]int32
		for i := range coef {
			coef[i] = int32(rng.Intn(16385)) - 8192
		}
		want := make([]uint16, 128)
		got := make([]uint16, 128)
		IDCT12ISlow(coef[:], want, 16)
		IDCT12(coef[:], got, 16)
		for i := range want {
			if want[i] != got[i] {
				t.Fatalf("iter %d: sample %d got %d want %d", iter, i, got[i], want[i])
			}
		}
	}
}
