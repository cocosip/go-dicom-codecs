//go:build amd64 && !purego

package j2ksimd

// ConvertMono16 normalizes a single-component 16-bit plane into int32 samples,
// eight samples at a time: dst[i] = signExtend(u16(src[2*i]) & mask, shift) -
// dcShift, where the sign extension is the shift pair raw<<shift>>shift. It
// returns the number of samples it wrote, always a multiple of eight, so the
// caller can finish the tail; src must hold at least len(dst) 16-bit samples.
// The assembly version is in convertmono16_amd64.s.
//
//go:noescape
func ConvertMono16(dst []int32, src []byte, mask, dcShift int32, shift uint) int
