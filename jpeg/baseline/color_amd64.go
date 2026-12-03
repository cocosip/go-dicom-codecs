//go:build amd64 && !purego

package baseline

// convertRowAVX2 converts count luma samples to interleaved RGB. cb and cr
// hold one sample per luma sample when dup is zero, or one sample per two
// luma samples (4:2:2) when dup is non-zero. count must be a multiple of 8.
//
//go:noescape
func convertRowAVX2(y, cb, cr, out *byte, count, dup int)

// convertPixels444AVX2 converts 4:4:4 planes to RGB using the AVX2 kernel.
func (d *Decoder) convertPixels444AVX2(yPlane, cbPlane, crPlane []byte, yWidth, cbWidth, crWidth int, pixelData []byte) {
	width := d.width &^ 7
	for y := 0; y < d.height; y++ {
		out := pixelData[y*d.width*3:]
		if width > 0 {
			convertRowAVX2(&yPlane[y*yWidth], &cbPlane[y*cbWidth], &crPlane[y*crWidth], &out[0], width, 0)
		}
		for x := width; x < d.width; x++ {
			yy := int(yPlane[y*yWidth+x])
			cb, cr := cbPlane[y*cbWidth+x], crPlane[y*crWidth+x]
			out[x*3] = clampToByte(yy + int(ycbcrCrR[cr]))
			out[x*3+1] = clampToByte(yy + int(ycbcrCbG[cb]) + int(ycbcrCrG[cr]))
			out[x*3+2] = clampToByte(yy + int(ycbcrCbB[cb]))
		}
	}
}

// convertPixels422AVX2 converts 4:2:2 planes to RGB using the AVX2 kernel.
func (d *Decoder) convertPixels422AVX2(yPlane, cbPlane, crPlane []byte, yWidth, cbWidth, crWidth int, pixelData []byte) {
	width := d.width &^ 7
	for y := 0; y < d.height; y++ {
		yRow := yPlane[y*yWidth:]
		cbRow := cbPlane[y*cbWidth:]
		crRow := crPlane[y*crWidth:]
		out := pixelData[y*d.width*3:]
		if width > 0 {
			convertRowAVX2(&yRow[0], &cbRow[0], &crRow[0], &out[0], width, 1)
		}
		for x := width; x < d.width; x++ {
			cb, cr := cbRow[x>>1], crRow[x>>1]
			yy := int(yRow[x])
			out[x*3] = clampToByte(yy + int(ycbcrCrR[cr]))
			out[x*3+1] = clampToByte(yy + int(ycbcrCbG[cb]) + int(ycbcrCrG[cr]))
			out[x*3+2] = clampToByte(yy + int(ycbcrCbB[cb]))
		}
	}
}
