//go:build !amd64 || purego

package jpegls

// interleave3Rows writes three decoded rows as interleaved bytes, three bytes
// per pixel.
func interleave3Rows(dst, r0, r1, r2 []byte) {
	interleave3RowsGo(dst, r0, r1, r2)
}
