package jpegls

// interleave3RowsGo writes three decoded rows as interleaved bytes, three bytes
// per pixel.
func interleave3RowsGo(dst, r0, r1, r2 []byte) {
	p := 0
	for x := range r0 {
		dst[p] = r0[x]
		dst[p+1] = r1[x]
		dst[p+2] = r2[x]
		p += 3
	}
}
