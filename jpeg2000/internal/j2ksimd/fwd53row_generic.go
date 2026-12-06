//go:build !amd64 || purego

package j2ksimd

// Forward53Cas0Row is the portable form of the cas0 forward 5/3 lifting over a
// whole contiguous row: the low-pass coefficients replace data[0:sn] and the
// high-pass coefficients replace data[sn:], where sn = (width+1)/2. tmp is
// caller scratch of at least len(data) elements. It runs the arithmetic of the
// even branch of the scalar line transform in the same order, so every width,
// including the two-sample row, produces the same coefficients.
func Forward53Cas0Row(data, tmp []int32) {
	width := len(data)
	if width <= 1 {
		return
	}

	sn := (width + 1) >> 1
	dn := width - sn

	// Predict: high[i] -= (low[i] + low[i+1]) >> 1.
	for i := 0; i < sn-1; i++ {
		tmp[sn+i] = data[2*i+1] - ((data[2*i] + data[2*i+2]) >> 1)
	}
	if width%2 == 0 {
		i := sn - 1
		tmp[sn+i] = data[2*i+1] - data[2*i]
	}

	// Update: low[i] += (high[i-1] + high[i] + 2) >> 2.
	data[0] += (tmp[sn] + tmp[sn] + 2) >> 2
	for i := 1; i < dn; i++ {
		data[i] = data[2*i] + ((tmp[sn+i-1] + tmp[sn+i] + 2) >> 2)
	}
	if width%2 == 1 {
		i := dn
		data[i] = data[2*i] + ((tmp[sn+i-1] + tmp[sn+i-1] + 2) >> 2)
	}

	copy(data[sn:], tmp[sn:sn+dn])
}
