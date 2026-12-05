//go:build !amd64 || purego

// Package j2ksimd holds the amd64 assembly kernels the JPEG 2000 codecs share:
// the four-by-four tile transpose, the four-lane cas0 5/3 lifting in both
// directions, the clamped sample packers, and the eight-quad HTJ2K
// cleanup-pass magnitude decode. Each kernel has a pure Go fallback for other
// architectures and for builds with -tags purego.
package j2ksimd

// HasAVX2 reports whether the current CPU and OS support AVX2. Only the amd64
// build has any AVX2 kernels, so it is always false here.
func HasAVX2() bool {
	return false
}

// DecodeMagSgnGroups is only reachable when HasAVX2 reports true.
func DecodeMagSgnGroups(out []uint32, width int, states []uint16, stride int, words []uint32, end int, north []uint32, height int, plane int32) uint32 {
	panic("j2ksimd: the MagSgn group kernel needs an amd64 AVX2 build")
}

// Transpose4x4 transposes a 4x4 tile: dst[i*dstStride+j] = src[j*srcStride+i].
func Transpose4x4(dst []int32, dstStride int, src []int32, srcStride int) {
	for j := 0; j < 4; j++ {
		row := src[j*srcStride : j*srcStride+4]
		for i := 0; i < 4; i++ {
			dst[i*dstStride+j] = row[i]
		}
	}
}

// Transpose4x4F32 transposes a 4x4 tile of float32 planes.
func Transpose4x4F32(dst []float32, dstStride int, src []float32, srcStride int) {
	for j := 0; j < 4; j++ {
		row := src[j*srcStride : j*srcStride+4]
		for i := 0; i < 4; i++ {
			dst[i*dstStride+j] = row[i]
		}
	}
}

// GatherQuads copies four-column quad strips of height rows into the quad-major
// block a column transform reads.
func GatherQuads(dst, src []int32, srcStride, quads, height int) {
	for y := 0; y < height; y++ {
		row := src[y*srcStride:]
		for q := 0; q < quads; q++ {
			at := q*4*height + y*4
			copy(dst[at:at+4], row[q*4:q*4+4])
		}
	}
}

// ScatterQuads writes the quad-major block back into the image columns.
func ScatterQuads(dst []int32, dstStride int, src []int32, quads, height int) {
	for y := 0; y < height; y++ {
		row := dst[y*dstStride:]
		for q := 0; q < quads; q++ {
			at := q*4*height + y*4
			copy(row[q*4:q*4+4], src[at:at+4])
		}
	}
}

// Inverse53Cas0x4 is the portable four-lane form of the cas0 inverse lifting.
// It runs the same arithmetic as inverse53_1D, one lane per iteration, over the
// interleaved quad layout the amd64 kernel uses, so both builds reconstruct the
// same samples.
func Inverse53Cas0x4(block []int32, base, height int, tmp []int32) {
	in := block[base:]
	out := tmp[:4*height]

	var s1n, d1n, s0n, d1c, s0c [4]int32
	sn := (height + 1) >> 1
	for l := range s1n {
		s1n[l] = in[l]
		d1n[l] = in[sn*4+l]
		s0n[l] = s1n[l] - ((d1n[l] + 1) >> 1)
	}

	i, j := 0, 1
	for ; i < height-3; i, j = i+2, j+1 {
		for l := range s1n {
			d1c[l] = d1n[l]
			s0c[l] = s0n[l]
			s1n[l] = in[j*4+l]
			d1n[l] = in[(sn+j)*4+l]
			s0n[l] = s1n[l] - ((d1c[l] + d1n[l] + 2) >> 2)
			out[i*4+l] = s0c[l]
			out[(i+1)*4+l] = d1c[l] + ((s0c[l] + s0n[l]) >> 1)
		}
	}
	for l := range s1n {
		out[i*4+l] = s0n[l]
	}
	if height&1 != 0 {
		for l := range s1n {
			v := in[((height-1)/2)*4+l] - ((d1n[l] + 1) >> 1)
			out[(height-1)*4+l] = v
			out[(height-2)*4+l] = d1n[l] + ((s0n[l] + v) >> 1)
		}
		return
	}
	for l := range s1n {
		out[(height-1)*4+l] = d1n[l] + s0n[l]
	}
}

// Forward53Cas0x4 is the portable four-lane form of the cas0 forward lifting.
// It runs the same arithmetic as the even branch of forward53_1D, one lane per
// iteration, over the interleaved quad layout the amd64 kernel uses, so both
// builds produce the same coefficients.
func Forward53Cas0x4(block []int32, base, height int, tmp []int32) {
	in := block[base:]
	out := tmp[:4*height]

	sn := (height + 1) >> 1

	// Predict step: the high-pass coefficients land in the second half of out.
	for i := 0; i < sn-1; i++ {
		for l := 0; l < 4; l++ {
			out[(sn+i)*4+l] = in[(2*i+1)*4+l] - ((in[(2*i)*4+l] + in[(2*i+2)*4+l]) >> 1)
		}
	}
	if height%2 == 0 {
		i := sn - 1
		for l := 0; l < 4; l++ {
			out[(sn+i)*4+l] = in[(2*i+1)*4+l] - in[(2*i)*4+l]
		}
	}

	// Update step: the low-pass coefficients take the first half of out.
	for l := 0; l < 4; l++ {
		out[l] = in[l] + ((out[sn*4+l] + out[sn*4+l] + 2) >> 2)
	}
	dn := height - sn
	for i := 1; i < dn; i++ {
		for l := 0; l < 4; l++ {
			out[i*4+l] = in[(2*i)*4+l] + ((out[(sn+i-1)*4+l] + out[(sn+i)*4+l] + 2) >> 2)
		}
	}
	if height%2 == 1 {
		i := dn
		for l := 0; l < 4; l++ {
			out[i*4+l] = in[(2*i)*4+l] + ((out[(sn+i-1)*4+l] + out[(sn+i-1)*4+l] + 2) >> 2)
		}
	}
}

// clampShift adds add and clamps into [lo, hi].
func clampShift(v, add, lo, hi int32) int32 {
	v += add
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// ConvertU16 writes each sample as two little-endian bytes, four at a time,
// after adding add, clamping to [lo, hi] and masking to mask.
func ConvertU16(dst []byte, src []int32, add, lo, hi, mask int32) {
	for i := 0; i+4 <= len(src); i += 4 {
		for j := 0; j < 4; j++ {
			val := clampShift(src[i+j], add, lo, hi) & mask
			dst[2*(i+j)] = byte(val)
			dst[2*(i+j)+1] = byte(val >> 8)
		}
	}
}

// ConvertU8 writes each sample as one byte, four at a time, after adding add
// and clamping to [lo, hi].
func ConvertU8(dst []byte, src []int32, add, lo, hi int32) {
	for i := 0; i+4 <= len(src); i += 4 {
		for j := 0; j < 4; j++ {
			dst[i+j] = byte(clampShift(src[i+j], add, lo, hi))
		}
	}
}

// InterleaveU8x3 packs three component planes into interleaved RGB bytes, four
// pixels at a time.
func InterleaveU8x3(dst []byte, c0, c1, c2 []int32, add, lo, hi int32) {
	for i := 0; i+4 <= len(c0); i += 4 {
		for j := 0; j < 4; j++ {
			dst[3*(i+j)] = byte(clampShift(c0[i+j], add, lo, hi))
			dst[3*(i+j)+1] = byte(clampShift(c1[i+j], add, lo, hi))
			dst[3*(i+j)+2] = byte(clampShift(c2[i+j], add, lo, hi))
		}
	}
}

// InterleaveU8x4 packs four component planes into interleaved bytes, four
// pixels at a time.
func InterleaveU8x4(dst []byte, c0, c1, c2, c3 []int32, add, lo, hi int32) {
	for i := 0; i+4 <= len(c0); i += 4 {
		for j := 0; j < 4; j++ {
			dst[4*(i+j)] = byte(clampShift(c0[i+j], add, lo, hi))
			dst[4*(i+j)+1] = byte(clampShift(c1[i+j], add, lo, hi))
			dst[4*(i+j)+2] = byte(clampShift(c2[i+j], add, lo, hi))
			dst[4*(i+j)+3] = byte(clampShift(c3[i+j], add, lo, hi))
		}
	}
}

// InterleaveU8x3RCT packs three Y/Cb/Cr planes into interleaved RGB bytes,
// four pixels at a time, undoing the reversible color transform first.
func InterleaveU8x3RCT(dst []byte, y, cb, cr []int32, add, lo, hi int32) {
	for i := 0; i+4 <= len(y); i += 4 {
		for j := 0; j < 4; j++ {
			yv, cbv, crv := y[i+j], cb[i+j], cr[i+j]
			gv := yv - ((cbv + crv) >> 2)
			dst[3*(i+j)] = byte(clampShift(crv+gv, add, lo, hi))
			dst[3*(i+j)+1] = byte(clampShift(gv, add, lo, hi))
			dst[3*(i+j)+2] = byte(clampShift(cbv+gv, add, lo, hi))
		}
	}
}

// InterleaveU16x3 packs three component planes into interleaved little-endian
// 16-bit samples, four pixels at a time.
func InterleaveU16x3(dst []byte, c0, c1, c2 []int32, add, lo, hi, mask int32) {
	for i := 0; i+4 <= len(c0); i += 4 {
		for j := 0; j < 4; j++ {
			v0 := clampShift(c0[i+j], add, lo, hi) & mask
			v1 := clampShift(c1[i+j], add, lo, hi) & mask
			v2 := clampShift(c2[i+j], add, lo, hi) & mask
			at := 6 * (i + j)
			dst[at] = byte(v0)
			dst[at+1] = byte(v0 >> 8)
			dst[at+2] = byte(v1)
			dst[at+3] = byte(v1 >> 8)
			dst[at+4] = byte(v2)
			dst[at+5] = byte(v2 >> 8)
		}
	}
}

// InterleaveU16x4 packs four component planes into interleaved little-endian
// 16-bit samples, four pixels at a time.
func InterleaveU16x4(dst []byte, c0, c1, c2, c3 []int32, add, lo, hi, mask int32) {
	for i := 0; i+4 <= len(c0); i += 4 {
		for j := 0; j < 4; j++ {
			v0 := clampShift(c0[i+j], add, lo, hi) & mask
			v1 := clampShift(c1[i+j], add, lo, hi) & mask
			v2 := clampShift(c2[i+j], add, lo, hi) & mask
			v3 := clampShift(c3[i+j], add, lo, hi) & mask
			at := 8 * (i + j)
			dst[at] = byte(v0)
			dst[at+1] = byte(v0 >> 8)
			dst[at+2] = byte(v1)
			dst[at+3] = byte(v1 >> 8)
			dst[at+4] = byte(v2)
			dst[at+5] = byte(v2 >> 8)
			dst[at+6] = byte(v3)
			dst[at+7] = byte(v3 >> 8)
		}
	}
}

// InterleaveU16x3RCT packs three Y/Cb/Cr planes into interleaved little-endian
// 16-bit samples, four pixels at a time, undoing the reversible color transform
// first.
func InterleaveU16x3RCT(dst []byte, y, cb, cr []int32, add, lo, hi, mask int32) {
	for i := 0; i+4 <= len(y); i += 4 {
		for j := 0; j < 4; j++ {
			yv, cbv, crv := y[i+j], cb[i+j], cr[i+j]
			gv := yv - ((cbv + crv) >> 2)
			rv := clampShift(crv+gv, add, lo, hi) & mask
			gpv := clampShift(gv, add, lo, hi) & mask
			bv := clampShift(cbv+gv, add, lo, hi) & mask
			at := 6 * (i + j)
			dst[at] = byte(rv)
			dst[at+1] = byte(rv >> 8)
			dst[at+2] = byte(gpv)
			dst[at+3] = byte(gpv >> 8)
			dst[at+4] = byte(bv)
			dst[at+5] = byte(bv >> 8)
		}
	}
}
