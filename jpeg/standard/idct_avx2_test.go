//go:build amd64 && !purego

package standard

import (
	"math/rand"
	"testing"
	"unsafe"
)

// The decoder must reproduce the JPEG reference's output byte for byte, so the AVX2
// kernel is checked against the scalar islow port rather than against a
// tolerance.

func idctAVX2(coef *[64]int32, out []byte, stride int) {
	idct8x8AVX2(coef, (*[64]byte)(unsafe.Pointer(&out[0])), stride)
}

func TestIDCTAVX2MatchesISlow(t *testing.T) {
	if !HasAVX2() {
		t.Skip("AVX2 not available")
	}
	rng := rand.New(rand.NewSource(1))
	want := make([]byte, 7*32+8)
	got := make([]byte, 7*32+8)
	for _, stride := range []int{8, 16, 32} {
		for _, limit := range []int32{1, 16, 512, 4096, 32000} {
			for iter := 0; iter < 200; iter++ {
				var coef [64]int32
				for i := range coef {
					coef[i] = int32(rng.Intn(int(2*limit+1))) - limit
				}
				for i := range want {
					want[i] = 0xAA
					got[i] = 0xAA
				}
				IDCTISlow(coef[:], want, stride)
				idctAVX2(&coef, got, stride)
				for i := range want {
					if want[i] != got[i] {
						t.Fatalf("stride %d limit %d iter %d: byte %d got %d want %d",
							stride, limit, iter, i, got[i], want[i])
					}
				}
			}
		}
	}
}

func TestIDCTAVX2DCAndFlatBlocks(t *testing.T) {
	if !HasAVX2() {
		t.Skip("AVX2 not available")
	}
	for _, dc := range []int32{-8192, -4096, -8, 0, 8, 1024, 4096, 8192} {
		var coef [64]int32
		coef[0] = dc
		want := make([]byte, 64)
		got := make([]byte, 64)
		IDCTISlow(coef[:], want, 8)
		idctAVX2(&coef, got, 8)
		for i := range want {
			if want[i] != got[i] {
				t.Fatalf("dc %d: byte %d got %d want %d", dc, i, got[i], want[i])
			}
		}
	}
}

func TestIDCTDispatchMatchesISlow(t *testing.T) {
	rng := rand.New(rand.NewSource(2))
	for iter := 0; iter < 100; iter++ {
		var coef [64]int32
		for i := range coef {
			coef[i] = int32(rng.Intn(8193)) - 4096
		}
		want := make([]byte, 128)
		got := make([]byte, 128)
		IDCTISlow(coef[:], want, 16)
		IDCT8x8(coef[:], got, 16)
		for i := range want {
			if want[i] != got[i] {
				t.Fatalf("iter %d: byte %d got %d want %d", iter, i, got[i], want[i])
			}
		}
	}
}
