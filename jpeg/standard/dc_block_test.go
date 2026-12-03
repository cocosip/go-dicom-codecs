package standard

import "testing"

// TestFillDCBlockMatchesIDCT pins the flat-block shortcut to the inverse
// transform: a block with only its DC coefficient must come out identical.
func TestFillDCBlockMatchesIDCT(t *testing.T) {
	const stride = 16
	coef := make([]int32, 64)
	want := make([]byte, 8*stride)
	got := make([]byte, 8*stride)
	for dc := -4096; dc <= 4096; dc++ {
		for i := range coef {
			coef[i] = 0
		}
		coef[0] = int32(dc)
		for i := range want {
			want[i] = 0xAA
			got[i] = 0xAA
		}
		IDCT8x8(coef, want, stride)
		FillDCBlock(int32(dc), got, stride)
		for y := 0; y < 8; y++ {
			for x := 0; x < 8; x++ {
				if want[y*stride+x] != got[y*stride+x] {
					t.Fatalf("dc=%d sample (%d,%d): FillDCBlock=%d IDCT8x8=%d",
						dc, y, x, got[y*stride+x], want[y*stride+x])
				}
			}
			for x := 8; x < stride; x++ {
				if got[y*stride+x] != 0xAA {
					t.Fatalf("dc=%d sample (%d,%d): FillDCBlock touched past the block", dc, y, x)
				}
			}
		}
	}
}
