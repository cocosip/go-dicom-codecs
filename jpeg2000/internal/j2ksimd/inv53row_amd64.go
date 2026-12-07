//go:build amd64 && !purego

package j2ksimd

// Inverse53Cas0Row is the AVX2 form of the cas0 inverse 5/3 lifting over a
// whole contiguous row: it consumes the low-pass coefficients in data[0:sn] and
// the high-pass coefficients in data[sn:], where sn = (width+1)/2, and writes
// the reconstructed samples back in place. tmp is caller scratch of at least
// len(data) elements, distinct from data. It runs the arithmetic of the even
// branch of the scalar line transform in the same order, so every row of at
// least eight samples produces the same samples. The wavelet pass only asks for
// rows of sixteen samples or more. The assembly version is in inv53row_amd64.s.
//
//go:noescape
func Inverse53Cas0Row(data, tmp []int32)
