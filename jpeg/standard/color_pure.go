//go:build !amd64 || purego

package standard

// yCbCrRow is the portable path; HasAVX2 reports false on this build.
func yCbCrRow(y, cb, cr, out []byte) {
	for x := range y {
		YCbCrPixel(out[3*x:], y[x], cb[x], cr[x])
	}
}
