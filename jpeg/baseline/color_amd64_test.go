//go:build amd64 && !purego

package baseline

import (
	"math/rand"
	"testing"
)

func refRow444(y, cb, cr []byte, width int) []byte {
	out := make([]byte, width*3)
	for x := 0; x < width; x++ {
		yy := int(y[x])
		c, r := cb[x], cr[x]
		out[x*3] = clampToByte(yy + int(ycbcrCrR[r]))
		out[x*3+1] = clampToByte(yy + int(ycbcrCbG[c]) + int(ycbcrCrG[r]))
		out[x*3+2] = clampToByte(yy + int(ycbcrCbB[c]))
	}
	return out
}

func refRow422(y, cb, cr []byte, width int) []byte {
	out := make([]byte, width*3)
	for x := 0; x < width; x++ {
		cbv, crv := cb[x>>1], cr[x>>1]
		yy := int(y[x])
		out[x*3] = clampToByte(yy + int(ycbcrCrR[crv]))
		out[x*3+1] = clampToByte(yy + int(ycbcrCbG[cbv]) + int(ycbcrCrG[crv]))
		out[x*3+2] = clampToByte(yy + int(ycbcrCbB[cbv]))
	}
	return out
}

func TestConvertRowAVX2MatchesScalar(t *testing.T) {
	if !hasAVX2() {
		t.Skip("AVX2 not available")
	}
	rng := rand.New(rand.NewSource(7))
	for _, width := range []int{8, 16, 24, 64, 720} {
		y := make([]byte, width)
		cb := make([]byte, width)
		cr := make([]byte, width)
		out := make([]byte, width*3)
		for iter := 0; iter < 32; iter++ {
			for i := range y {
				y[i] = byte(rng.Intn(256))
				cb[i] = byte(rng.Intn(256))
				cr[i] = byte(rng.Intn(256))
			}
			want := refRow444(y, cb, cr, width)
			convertRowAVX2(&y[0], &cb[0], &cr[0], &out[0], width, 0)
			for i := range want {
				if out[i] != want[i] {
					t.Fatalf("444 width=%d: byte %d = %d, want %d", width, i, out[i], want[i])
				}
			}
			want = refRow422(y, cb, cr, width)
			convertRowAVX2(&y[0], &cb[0], &cr[0], &out[0], width, 1)
			for i := range want {
				if out[i] != want[i] {
					t.Fatalf("422 width=%d: byte %d = %d, want %d", width, i, out[i], want[i])
				}
			}
		}
	}
	// Edge values: extreme chroma/luma combinations.
	y := make([]byte, 32)
	cb := make([]byte, 32)
	cr := make([]byte, 32)
	for i := 0; i < 32; i++ {
		y[i] = byte(i * 8)
		cb[i] = byte(255 - i*7)
		cr[i] = byte(i * 9)
	}
	out := make([]byte, 96)
	for _, dup := range []int{0, 1} {
		want := refRow444(y, cb, cr, 32)
		if dup == 1 {
			want = refRow422(y, cb, cr, 32)
		}
		convertRowAVX2(&y[0], &cb[0], &cr[0], &out[0], 32, dup)
		for i := range want {
			if out[i] != want[i] {
				t.Fatalf("edge dup=%d: byte %d = %d, want %d", dup, i, out[i], want[i])
			}
		}
	}
}
