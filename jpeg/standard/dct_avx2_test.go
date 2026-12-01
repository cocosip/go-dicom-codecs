//go:build amd64 && !purego

package standard

import (
	"math/rand"
	"testing"
	"unsafe"
)

func requireDCTAVX2(t *testing.T) {
	t.Helper()
	if !HasAVX2() {
		t.Skip("AVX2 not available")
	}
}

// checkDCTAVX2 calls the scalar fallback and the AVX2 kernel directly and
// requires every coefficient to match. input must hold at least 7*stride+8
// bytes and stride must be at least 8.
func checkDCTAVX2(t *testing.T, label string, input []byte, stride int) {
	t.Helper()
	var want, got [64]int32
	dctISlowScalar(input, stride, want[:])
	dctAVX2((*[64]byte)(unsafe.Pointer(&input[0])), stride, (*[64]int32)(unsafe.Pointer(&got[0])))
	for i := range want {
		if want[i] != got[i] {
			t.Fatalf("%s: coef[%d]: scalar=%d avx2=%d", label, i, want[i], got[i])
		}
	}
}

func TestDCTAVX2ConstantBlocks(t *testing.T) {
	requireDCTAVX2(t)
	buf := make([]byte, 64)
	for v := 0; v < 256; v++ {
		for i := range buf {
			buf[i] = byte(v)
		}
		checkDCTAVX2(t, "constant", buf, 8)
	}
}

func TestDCTAVX2RandomBlocks(t *testing.T) {
	requireDCTAVX2(t)
	rng := rand.New(rand.NewSource(42))
	for _, stride := range []int{8, 16, 33, 1920} {
		buf := make([]byte, 7*stride+8)
		for n := 0; n < 2500; n++ {
			for i := range buf {
				buf[i] = byte(rng.Intn(256))
			}
			checkDCTAVX2(t, "random", buf, stride)
		}
	}
}

func TestDCTAVX2EdgeValues(t *testing.T) {
	requireDCTAVX2(t)
	const stride = 16
	buf := make([]byte, 7*stride+8)

	patterns := []func(x, y int) byte{
		func(_, _ int) byte { return 0 },
		func(_, _ int) byte { return 255 },
		func(x, y int) byte {
			if (x+y)&1 == 0 {
				return 255
			}
			return 0
		},
		func(x, y int) byte { return byte((y*8 + x) * 4) },
		func(x, y int) byte { return byte(255 - (y*8+x)*4) },
	}
	for _, pattern := range patterns {
		for y := 0; y < 8; y++ {
			for x := 0; x < 8; x++ {
				buf[y*stride+x] = pattern(x, y)
			}
		}
		checkDCTAVX2(t, "pattern", buf, stride)
	}

	// Single extreme pixel and single-row/column extremes.
	for p := 0; p < 64; p++ {
		for i := range buf {
			buf[i] = 0
		}
		buf[(p/8)*stride+p%8] = 255
		checkDCTAVX2(t, "single", buf, stride)
	}
	for p := 0; p < 8; p++ {
		for i := range buf {
			buf[i] = 0
		}
		for x := 0; x < 8; x++ {
			buf[p*stride+x] = 255
			buf[x*stride+p] = 255
		}
		checkDCTAVX2(t, "line", buf, stride)
	}

	// Every byte value once per position class.
	for v := 0; v < 256; v++ {
		for i := range buf {
			buf[i] = 0
		}
		buf[v%64/8*stride+v%8] = byte(v)
		checkDCTAVX2(t, "value", buf, stride)
	}
}

func TestDCTAVX2Strides(t *testing.T) {
	requireDCTAVX2(t)
	for _, stride := range []int{8, 9, 16, 33, 1920} {
		buf := make([]byte, 7*stride+8)
		for i := range buf {
			buf[i] = byte(i%251 + 2)
		}
		checkDCTAVX2(t, "stride", buf, stride)
	}
}

func TestDCTISlowDispatchMatchesScalar(t *testing.T) {
	requireDCTAVX2(t)
	rng := rand.New(rand.NewSource(7))
	for _, stride := range []int{8, 16, 33} {
		buf := make([]byte, 7*stride+8)
		for i := range buf {
			buf[i] = byte(rng.Intn(256))
		}
		var want, got [64]int32
		dctISlowScalar(buf, stride, want[:])
		DCTISlow(buf, stride, got[:])
		for i := range want {
			if want[i] != got[i] {
				t.Fatalf("stride %d: coef[%d]: scalar=%d dispatch=%d", stride, i, want[i], got[i])
			}
		}
	}
}

func TestDCTISlowNarrowStrideFallback(t *testing.T) {
	// Stride below 8 makes the scalar rows overlap; the dispatch must keep the
	// scalar result instead of handing the block to the 8-byte-wide kernel.
	const stride = 4
	buf := make([]byte, 7*stride+8)
	for i := range buf {
		buf[i] = byte(i*13 + 5)
	}
	var want, got [64]int32
	dctISlowScalar(buf, stride, want[:])
	DCTISlow(buf, stride, got[:])
	for i := range want {
		if want[i] != got[i] {
			t.Fatalf("coef[%d]: scalar=%d dispatch=%d", i, want[i], got[i])
		}
	}
}

var dctBenchSink int32

func benchmarkDCT(b *testing.B, fn func([]byte, int, []int32)) {
	const stride = 16
	buf := make([]byte, 7*stride+8)
	for i := range buf {
		buf[i] = byte(i*37 + 11)
	}
	coef := make([]int32, 64)
	b.SetBytes(64)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		fn(buf, stride, coef)
	}
	dctBenchSink = coef[0]
}

func BenchmarkDCTISlowScalar(b *testing.B) {
	benchmarkDCT(b, dctISlowScalar)
}

func BenchmarkDCTAVX2(b *testing.B) {
	if !HasAVX2() {
		b.Skip("AVX2 not available")
	}
	benchmarkDCT(b, func(input []byte, stride int, coef []int32) {
		dctAVX2((*[64]byte)(unsafe.Pointer(&input[0])), stride, (*[64]int32)(unsafe.Pointer(&coef[0])))
	})
}

func BenchmarkDCTISlow(b *testing.B) {
	if !HasAVX2() {
		b.Skip("AVX2 not available")
	}
	benchmarkDCT(b, DCTISlow)
}
