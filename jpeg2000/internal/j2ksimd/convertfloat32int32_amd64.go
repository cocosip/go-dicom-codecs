//go:build amd64 && !purego

package j2ksimd

// RoundFloat32ToInt32 scales and rounds a float32 plane to int32, eight
// samples at a time: dst[i] = round-half-to-even(float32(src[i]) * scale).
//
// VCVTPS2DQ rounds with the MXCSR rounding mode (round to nearest, ties to
// even), which is exactly math.RoundToEven on the widened float32, so the
// kernel matches the scalar loop bit for bit. It returns the number of samples
// it wrote, always a multiple of eight, so the caller can finish the tail; src
// must hold at least len(dst) samples. The assembly is in
// convertfloat32int32_amd64.s.
//
// The match holds while every scaled sample is inside the int32 range, which
// holds for every coefficient a conformant codestream produces: outside it the
// instruction yields the integer indefinite value while Go's float-to-int
// conversion wraps, and the two disagree by design rather than by rounding.
//
//go:noescape
func RoundFloat32ToInt32(dst []int32, src []float32, scale float32) int
