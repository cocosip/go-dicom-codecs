//go:build !amd64 || purego

package j2ksimd

// GatherOctsF32 copies eight-column oct strips of height rows into the
// oct-major block an eight-lane column transform reads.
func GatherOctsF32(dst, src []float32, srcStride, octs, height int) {
	for y := 0; y < height; y++ {
		row := src[y*srcStride:]
		for o := 0; o < octs; o++ {
			at := o*8*height + y*8
			copy(dst[at:at+8], row[o*8:o*8+8])
		}
	}
}

// ScatterOctsF32 writes the oct-major float32 block back into the image
// columns.
func ScatterOctsF32(dst []float32, dstStride int, src []float32, octs, height int) {
	for y := 0; y < height; y++ {
		row := dst[y*dstStride:]
		for o := 0; o < octs; o++ {
			at := o*8*height + y*8
			copy(row[o*8:o*8+8], src[at:at+8])
		}
	}
}

// dwt97EvenStep8 is dwt97EvenStep over eight lanes. Both run the same
// arithmetic as the scalar line transform, so the wide fallback keeps the
// amd64 kernel's coefficients.
func dwt97EvenStep8(buf []float32, height, count int, c float32) {
	if count <= 0 {
		return
	}
	for l := 0; l < 8; l++ {
		v := buf[8+l]
		buf[l] = dwt97Add(buf[l], dwt97Mul(dwt97Add(v, v), c))
	}
	for i := 1; i < count; i++ {
		for l := 0; l < 8; l++ {
			s := dwt97Add(buf[(2*i-1)*8+l], buf[(2*i+1)*8+l])
			buf[2*i*8+l] = dwt97Add(buf[2*i*8+l], dwt97Mul(s, c))
		}
	}
	if height&1 != 0 {
		for l := 0; l < 8; l++ {
			v := buf[(2*count-1)*8+l]
			buf[2*count*8+l] = dwt97Add(buf[2*count*8+l], dwt97Mul(dwt97Add(v, v), c))
		}
	}
}

// dwt97OddStep8 is dwt97OddStep over eight lanes.
func dwt97OddStep8(buf []float32, height, count int, c float32) {
	if count <= 0 {
		return
	}
	for i := 0; i < count-1; i++ {
		for l := 0; l < 8; l++ {
			s := dwt97Add(buf[2*i*8+l], buf[(2*i+2)*8+l])
			buf[(2*i+1)*8+l] = dwt97Add(buf[(2*i+1)*8+l], dwt97Mul(s, c))
		}
	}
	i := count - 1
	for l := 0; l < 8; l++ {
		left := buf[2*i*8+l]
		right := left
		if height&1 != 0 {
			right = buf[(2*i+2)*8+l]
		}
		buf[(2*i+1)*8+l] = dwt97Add(buf[(2*i+1)*8+l], dwt97Mul(dwt97Add(left, right), c))
	}
}

// Inverse97Cas0x8 is the portable eight-lane form of the cas0 inverse 9/7
// lifting.
func Inverse97Cas0x8(block []float32, base, height int, tmp []float32, kLow, kHigh float32) {
	in := block[base : base+8*height]
	out := tmp[:8*height]
	lowCount := (height + 1) >> 1
	count := height >> 1
	for i := 0; i < count; i++ {
		for l := 0; l < 8; l++ {
			out[2*i*8+l] = dwt97Mul(in[i*8+l], kLow)
			out[(2*i+1)*8+l] = dwt97Mul(in[(lowCount+i)*8+l], kHigh)
		}
	}
	if height&1 != 0 {
		for l := 0; l < 8; l++ {
			out[2*count*8+l] = dwt97Mul(in[count*8+l], kLow)
		}
	}
	dwt97EvenStep8(out, height, count, float32(-dwt97Delta))
	dwt97OddStep8(out, height, count, float32(-dwt97Gamma))
	dwt97EvenStep8(out, height, count, float32(-dwt97Beta))
	dwt97OddStep8(out, height, count, float32(-dwt97Alpha))
}

// Forward97Cas0x8 is the portable eight-lane form of the cas0 forward 9/7
// lifting.
func Forward97Cas0x8(block []float32, base, height int, out []float32) {
	in := block[base : base+8*height]
	dst := out[:8*height]
	count := height >> 1
	dwt97OddStep8(in, height, count, float32(dwt97Alpha))
	dwt97EvenStep8(in, height, count, float32(dwt97Beta))
	dwt97OddStep8(in, height, count, float32(dwt97Gamma))
	dwt97EvenStep8(in, height, count, float32(dwt97Delta))

	k := float32(dwt97K)
	invK := float32(1) / k
	for y := 0; y < height; y++ {
		c := invK
		if y&1 != 0 {
			c = k
		}
		for l := 0; l < 8; l++ {
			in[y*8+l] = dwt97Mul(in[y*8+l], c)
		}
	}
	lowCount := (height + 1) >> 1
	for i := 0; i < lowCount; i++ {
		copy(dst[i*8:i*8+8], in[2*i*8:2*i*8+8])
	}
	for i := 0; i < count; i++ {
		copy(dst[(lowCount+i)*8:(lowCount+i)*8+8], in[(2*i+1)*8:(2*i+1)*8+8])
	}
}
