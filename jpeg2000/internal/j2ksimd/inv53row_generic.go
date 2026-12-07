//go:build !amd64 || purego

package j2ksimd

// Inverse53Cas0Row is the portable form of the cas0 inverse 5/3 lifting over a
// whole contiguous row: it consumes the low-pass coefficients in data[0:sn] and
// the high-pass coefficients in data[sn:], where sn = (width+1)/2, and writes
// the reconstructed samples back in place. tmp is caller scratch of at least
// len(data) elements, distinct from data. It runs the arithmetic of the even
// branch of the scalar line transform in the same order, so every row produces
// the same samples.
func Inverse53Cas0Row(data, tmp []int32) {
	width := len(data)
	if width <= 1 {
		return
	}
	if width == 2 {
		// Scalar special case: one low- and one high-pass coefficient.
		s0 := data[0] - ((data[1] + 1) >> 1)
		tmp[0] = s0
		tmp[1] = data[1] + s0
		copy(data, tmp)
		return
	}

	sn := (width + 1) >> 1

	s0 := data[0] - ((data[sn] + 1) >> 1)
	tmp[0] = s0
	end := sn - 1
	if width&1 != 0 {
		end = sn - 2
	}
	for j := 1; j <= end; j++ {
		s0 = data[j] - ((data[sn+j-1] + data[sn+j] + 2) >> 2)
		tmp[2*j] = s0
		tmp[2*j-1] = data[sn+j-1] + ((tmp[2*j-2] + s0) >> 1)
	}
	if width&1 != 0 {
		last := data[sn-1] - ((data[width-1] + 1) >> 1)
		tmp[width-1] = last
		tmp[width-2] = data[width-1] + ((tmp[width-3] + last) >> 1)
	} else {
		tmp[width-1] = data[width-1] + tmp[width-2]
	}

	copy(data, tmp)
}
