//go:build amd64 && !purego

package j2ksimd

// Forward97Cas0x8Dst runs the cas0 forward irreversible 9/7 lifting on each of
// octs adjacent octs and writes the scaled coefficients straight into the image
// rows instead of a contiguous result block: block[base+y*8+l] holds sample y of
// lane l of oct o at block[base+o*8*height+y*8+l], the low-pass coefficients
// land at dst[i*dstStride+8*o+l] scaled by 1/K and the high-pass ones at
// dst[(lowCount+i)*dstStride+8*o+l] scaled by K. It keeps Forward97Cas0x8's
// per-operation float32 rounding. The assembly version is in dwt97octdst_amd64.s.
//
//go:noescape
func Forward97Cas0x8Dst(block []float32, base, octs, height int, dst []float32, dstStride int)
