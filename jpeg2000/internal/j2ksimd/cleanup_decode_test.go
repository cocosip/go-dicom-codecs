package j2ksimd

import "testing"

// UnpackMagSgn replaced the scalar magnitude/sign loop of the cleanup decoder,
// so it has to produce the same coefficients for every shift and for words
// that span both signs.

func refUnpack(dst []int32, src []uint32, shift int) {
	for i, v := range src {
		mag := int32(v&0x7FFFFFFF) >> uint(shift)
		if v&0x80000000 != 0 {
			mag = -mag
		}
		dst[i] = mag
	}
}

func TestUnpackMagSgnMatchesScalarLoop(t *testing.T) {
	words := make([]uint32, 67)
	state := uint32(0x12345678)
	for i := range words {
		state = state*1664525 + 1013904223
		words[i] = state
	}
	// Values that exercise the mask, the sign and the shift boundaries.
	edges := []uint32{0, 1, 0x7FFFFFFF, 0x80000000, 0xFFFFFFFF, 0x7FFFFFFE, 0x80000001}
	copy(words, edges)

	for _, shift := range []int{0, 1, 15, 30, 31} {
		want := make([]int32, len(words))
		refUnpack(want, words, shift)
		for _, n := range []int{0, 1, 7, 8, 9, 16, len(words)} {
			got := make([]int32, n)
			for i := range got {
				got[i] = 0x5A5A5A5A // the kernel must overwrite every element
			}
			UnpackMagSgn(got, words[:n], shift)
			for i := range want[:n] {
				if got[i] != want[i] {
					t.Fatalf("shift=%d n=%d: sample %d = %#x, want %#x",
						shift, n, i, uint32(got[i]), uint32(want[i]))
				}
			}
		}
	}
}
