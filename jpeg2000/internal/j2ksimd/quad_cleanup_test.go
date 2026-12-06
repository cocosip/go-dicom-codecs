package j2ksimd

import (
	"math/bits"
	"testing"
)

// The two-quad extraction kernel has to match the cleanup encoder's per-sample
// arithmetic for every bit-plane shift and for the full sign-magnitude word
// range, including zero, the largest magnitudes and negative samples.
func TestPrepareQuadPairMatchesScalar(t *testing.T) {
	if !HasAVX2() {
		t.Skip("AVX2 kernel is not available on this CPU")
	}
	ref := func(cb []uint32, top, below, shift int) (packed, rho uint32, eQ [8]int32, s [8]uint32) {
		for i := 0; i < 8; i++ {
			row := top
			if i&1 != 0 {
				row = below
			}
			v := cb[row+i>>1]
			val := (v + v) >> uint(shift)
			val &= ^uint32(1)
			if val == 0 {
				continue
			}
			rho |= 1 << uint(i)
			eQ[i] = int32(bits.Len32(val - 1))
			s[i] = val - 2 + (v >> 31)
		}
		var eMax [2]uint32
		for i := 0; i < 8; i++ {
			if uint32(eQ[i]) > eMax[i/4] {
				eMax[i/4] = uint32(eQ[i])
			}
		}
		// Expected-significance bits: the significant samples whose exponent
		// equals their quad's maximum.
		var eps [2]uint32
		for i := 0; i < 8; i++ {
			if rho&(1<<uint(i)) != 0 && uint32(eQ[i]) == eMax[i/4] {
				eps[i/4] |= 1 << uint(i%4)
			}
		}
		packed = rho | eMax[0]<<8 | eMax[1]<<16 | eps[0]<<24 | eps[1]<<28
		return packed, rho, eQ, s
	}

	state := uint32(0x12345678)
	next := func() uint32 {
		state ^= state << 13
		state ^= state >> 17
		state ^= state << 5
		return state
	}
	values := []uint32{0, 1, 2, 3, 0x7FFFFFFF, 0x80000000, 0x80000001, 0xFFFFFFFE, 0xFFFFFFFF}
	for shift := 1; shift <= 30; shift++ {
		for trial := 0; trial < 200; trial++ {
			block := make([]uint32, 40)
			for i := range block {
				if trial < len(values) {
					block[i] = values[(i+trial)%len(values)]
				} else {
					block[i] = next() | (next()&1)<<31
				}
			}
			for top := 0; top+8 <= len(block); top++ {
				below := top + 4
				wantPacked, wantRho, wantEQ, wantS := ref(block, top, below, shift)
				var eQ [8]int32
				var s [8]uint32
				gotPacked := PrepareQuadPair(block, top, below, shift, eQ[:], s[:])
				if gotPacked != wantPacked {
					t.Fatalf("shift=%d top=%d: packed=%08x, want %08x", shift, top, gotPacked, wantPacked)
				}
				for i := range eQ {
					if eQ[i] != wantEQ[i] {
						t.Fatalf("shift=%d top=%d lane %d: eQ=%d want %d",
							shift, top, i, eQ[i], wantEQ[i])
					}
					// The writer reads a lane's residual magnitude only when
					// its significance bit is set.
					if wantRho&(1<<uint(i)) != 0 && s[i] != wantS[i] {
						t.Fatalf("shift=%d top=%d lane %d: eQ=%d want %d, s=%08x want %08x",
							shift, top, i, eQ[i], wantEQ[i], s[i], wantS[i])
					}
				}
			}
		}
	}
}
