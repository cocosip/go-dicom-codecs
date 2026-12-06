//go:build !amd64 || purego

package j2ksimd

// Forward97Cas0x8Dst is the portable form of the fused forward eight-lane
// kernel: it lifts each of octs octs in place in block, then scales and
// deinterleaves them straight into the destination rows.
func Forward97Cas0x8Dst(block []float32, base, octs, height int, dst []float32, dstStride int) {
	count := height >> 1
	lowCount := (height + 1) >> 1
	for o := 0; o < octs; o++ {
		in := block[base+o*8*height:][:8*height]
		dwt97OddStep8(in, height, count, float32(dwt97Alpha))
		dwt97EvenStep8(in, height, count, float32(dwt97Beta))
		dwt97OddStep8(in, height, count, float32(dwt97Gamma))
		dwt97EvenStep8(in, height, count, float32(dwt97Delta))
	}

	k := float32(dwt97K)
	invK := float32(1) / k
	for i := 0; i < count; i++ {
		for o := 0; o < octs; o++ {
			in := block[base+o*8*height:]
			at := o * 8
			for l := 0; l < 8; l++ {
				dst[i*dstStride+at+l] = dwt97Mul(in[2*i*8+l], invK)
				dst[(lowCount+i)*dstStride+at+l] = dwt97Mul(in[(2*i+1)*8+l], k)
			}
		}
	}
	if height&1 != 0 {
		for o := 0; o < octs; o++ {
			in := block[base+o*8*height:]
			at := o * 8
			for l := 0; l < 8; l++ {
				dst[count*dstStride+at+l] = dwt97Mul(in[2*count*8+l], invK)
			}
		}
	}
}
