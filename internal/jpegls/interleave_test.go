package jpegls

import "testing"

// The kernel and the scalar loop must agree on every byte, including the tail
// that is not a whole block of sixteen pixels.
func TestInterleave3RowsMatchesScalar(t *testing.T) {
	for _, n := range []int{1, 5, 15, 16, 17, 33, 512} {
		dst := make([]byte, n*3)
		want := make([]byte, n*3)
		r0 := make([]byte, n)
		r1 := make([]byte, n)
		r2 := make([]byte, n)
		for i := 0; i < n; i++ {
			r0[i] = byte(i * 3)
			r1[i] = byte(i * 5)
			r2[i] = byte(i * 7)
		}
		interleave3Rows(dst, r0, r1, r2)
		interleave3RowsGo(want, r0, r1, r2)
		for i := range want {
			if dst[i] != want[i] {
				t.Fatalf("width %d: byte %d = %d, want %d", n, i, dst[i], want[i])
			}
		}
	}
}
