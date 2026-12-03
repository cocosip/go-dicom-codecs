//go:build !amd64 || purego

package baseline

func hasAVX2() bool { return false }

func (d *Decoder) convertPixels422AVX2(yPlane, cbPlane, crPlane []byte, yWidth, cbWidth, crWidth int, pixelData []byte) {
	d.convertPixels422(yPlane, cbPlane, crPlane, yWidth, cbWidth, crWidth, pixelData)
}

func (d *Decoder) convertPixels444AVX2(yPlane, cbPlane, crPlane []byte, yWidth, cbWidth, crWidth int, pixelData []byte) {
	d.convertPixelsIdentity(yPlane, cbPlane, crPlane, yWidth, cbWidth, crWidth, pixelData)
}
