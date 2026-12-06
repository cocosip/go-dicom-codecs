//go:build !amd64 || purego

package j2ksimd

// MaxAbs returns the largest absolute value in data, leaving out the most
// negative int32 because it has no positive absolute value.
func MaxAbs(data []int32) int32 {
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

// CodeblockWords writes the sign/magnitude words of one code block and folds
// the OR of their magnitudes into maxVal, one sample at a time.
func CodeblockWords(dst []uint32, data []int32, shift uint, maxVal *uint32) {
	n := len(data)
	if len(dst) < n {
		n = len(dst)
	}
	var or uint32
	for i := 0; i < n; i++ {
		v := data[i]
		sign := uint32(0)
		if v < 0 {
			sign = 0x80000000
			v = -v
		}
		val := uint32(v) << shift
		dst[i] = sign | val
		or |= val
	}
	*maxVal = or
}
