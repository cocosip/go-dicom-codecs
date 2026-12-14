//go:build !amd64 || purego

package j2ksimd

import "math"

// RoundFloat32ToInt32 scales and rounds a float32 plane to int32, eight
// samples at a time: dst[i] = round-half-to-even(float32(src[i]) * scale). It
// returns the number of samples it wrote, always a multiple of eight, so the
// caller can finish the tail; src must hold at least len(dst) samples.
func RoundFloat32ToInt32(dst []int32, src []float32, scale float32) int {
	done := len(dst) &^ 7
	for i := 0; i < done; i++ {
		dst[i] = int32(math.RoundToEven(float64(src[i] * scale)))
	}
	return done
}
