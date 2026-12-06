//go:build amd64 && !purego

package j2ksimd

// ConvertInt32ToFloat32 normalizes an int32 plane into float32 samples, eight
// at a time: dst[i] = float32(src[i]-levelShift) * scale. Every encoder sample
// fits in 16 bits, so the integer-to-float conversion is exact and matches the
// Go conversion bit for bit. It returns the number of samples it wrote, always
// a multiple of eight, so the caller can finish the tail; src must hold at
// least len(dst) samples. The assembly version is in convertfloat32_amd64.s.
//
//go:noescape
func ConvertInt32ToFloat32(dst []float32, src []int32, levelShift int32, scale float32) int
