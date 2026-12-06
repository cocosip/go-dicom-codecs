//go:build amd64 && !purego

package j2ksimd

import (
	"math"
	"math/rand/v2"
	"testing"
)

// codeblockWordsScalar is the reference the eight-lane kernel must reproduce
// bit for bit, including the most negative int32 and both shift regimes.
func codeblockWordsScalar(dst []uint32, data []int32, shift uint) uint32 {
	var or uint32
	for i, v := range data {
		sign := uint32(0)
		mag := v
		if mag < 0 {
			sign = 0x80000000
			mag = -mag
		}
		val := uint32(mag) << shift
		dst[i] = sign | val
		or |= val
	}
	return or
}

func TestCodeblockWordsMatchesScalar(t *testing.T) {
	rng := rand.New(rand.NewPCG(7, 11))
	edges := []int32{0, 1, -1, 2, -2, math.MaxInt32, math.MinInt32, math.MinInt32 + 1, 0x40000000, -0x40000000}
	for _, kmax := range []int{1, 2, 8, 15, 16, 30} {
		shift := uint(31 - kmax)
		ceiling := int64(1) << uint(kmax)
		for _, n := range []int{0, 1, 7, 8, 9, 15, 16, 17, 64, 65, 4096} {
			data := make([]int32, n)
			for i := range data {
				if rng.IntN(4) == 0 {
					data[i] = edges[rng.IntN(len(edges))]
				} else {
					data[i] = int32(rng.Int64N(ceiling)) - int32(ceiling/2)
				}
			}
			want := make([]uint32, n)
			wantMax := codeblockWordsScalar(want, data, shift)

			got := make([]uint32, n)
			var gotMax uint32
			CodeblockWords(got, data, shift, &gotMax)

			for i := range want {
				if got[i] != want[i] {
					t.Fatalf("kmax=%d n=%d: word %d = %08x, want %08x", kmax, n, i, got[i], want[i])
				}
			}
			if gotMax != wantMax {
				t.Fatalf("kmax=%d n=%d: maxVal %08x, want %08x", kmax, n, gotMax, wantMax)
			}
		}
	}
}

// TestCodeblockWordsEightLane pins the kernel itself, so the eight-lane path is
// checked on a machine where the portable wrapper might take the scalar tail.
func TestCodeblockWordsEightLane(t *testing.T) {
	if !HasAVX2() {
		t.Skip("AVX2 not available")
	}
	rng := rand.New(rand.NewPCG(3, 5))
	for _, shift := range []uint{0, 1, 17, 30} {
		for _, n := range []int{8, 16, 24, 4096} {
			data := make([]int32, n)
			for i := range data {
				switch rng.IntN(8) {
				case 0:
					data[i] = math.MinInt32
				case 1:
					data[i] = math.MaxInt32
				default:
					data[i] = int32(rng.Uint32())
				}
			}
			want := make([]uint32, n)
			wantMax := codeblockWordsScalar(want, data, shift)

			got := make([]uint32, n)
			var gotMax uint32
			codeblockWords8(got, data, shift, &gotMax)

			for i := range want {
				if got[i] != want[i] {
					t.Fatalf("shift=%d n=%d: word %d = %08x, want %08x", shift, n, i, got[i], want[i])
				}
			}
			if gotMax != wantMax {
				t.Fatalf("shift=%d n=%d: maxVal %08x, want %08x", shift, n, gotMax, wantMax)
			}
		}
	}
}

// maxAbsScalar is the reference for the vector reduction: the most negative
// int32 has no positive absolute value and so is never the maximum.
func maxAbsScalar(data []int32) int32 {
	var m int32
	for _, v := range data {
		if v < 0 {
			v = -v
		}
		if v > m {
			m = v
		}
	}
	return m
}

func TestMaxAbsMatchesScalar(t *testing.T) {
	rng := rand.New(rand.NewPCG(13, 17))
	edges := []int32{0, 1, -1, math.MaxInt32, math.MinInt32, math.MinInt32 + 1, -0x40000000}
	for _, n := range []int{0, 1, 7, 8, 9, 15, 16, 31, 64, 4095, 4096} {
		for _, mode := range []int{0, 1, 2} {
			data := make([]int32, n)
			for i := range data {
				switch mode {
				case 0:
					data[i] = edges[rng.IntN(len(edges))]
				case 1:
					data[i] = math.MinInt32 // nothing to find
				default:
					data[i] = int32(rng.Int64N(1 << 20)) - (1 << 19)
				}
			}
			if got, want := MaxAbs(data), maxAbsScalar(data); got != want {
				t.Fatalf("n=%d mode=%d: MaxAbs = %d, want %d", n, mode, got, want)
			}
		}
	}
}

// TestMaxAbsEightLane pins the kernel directly so the eight-lane path is covered
// even when the portable wrapper decides the tail.
func TestMaxAbsEightLane(t *testing.T) {
	if !HasAVX2() {
		t.Skip("AVX2 not available")
	}
	rng := rand.New(rand.NewPCG(19, 23))
	for _, n := range []int{8, 16, 24, 4096} {
		data := make([]int32, n)
		for i := range data {
			switch rng.IntN(6) {
			case 0:
				data[i] = math.MinInt32
			case 1:
				data[i] = math.MaxInt32
			default:
				data[i] = int32(rng.Int64N(1 << 30))
			}
		}
		var got int32
		maxAbs8(data, &got)
		if want := maxAbsScalar(data); got != want {
			t.Fatalf("n=%d: maxAbs8 = %d, want %d", n, got, want)
		}
	}
}
