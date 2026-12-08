//go:build amd64 && !purego

package standard

// yCbCrRowAVX2 converts count luma samples of one row to interleaved RGB with
// the JPEG reference's rounding. Chroma must be full width and count a multiple of 8.
//
//go:noescape
func yCbCrRowAVX2(y, cb, cr, out *byte, count int)

func yCbCrRow(y, cb, cr, out []byte) {
	yCbCrRowAVX2(&y[0], &cb[0], &cr[0], &out[0], len(y))
}
