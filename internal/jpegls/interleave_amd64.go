//go:build amd64 && !purego

package jpegls

//go:noescape
func interleave3Bytes(dst, r0, r1, r2 []byte)

func cpuid(eax, ecx uint32) (a, b, c, d uint32)

var hasSSSE3 = detectSSSE3()

func detectSSSE3() bool {
	maxLeaf, _, _, _ := cpuid(0, 0)
	if maxLeaf < 1 {
		return false
	}
	_, _, c1, _ := cpuid(1, 0)
	const ssse3 = 1 << 9
	return c1&ssse3 != 0
}

// interleave3Rows writes three decoded rows as interleaved bytes, three bytes
// per pixel. Blocks of sixteen pixels go through a shuffle kernel.
func interleave3Rows(dst, r0, r1, r2 []byte) {
	n := len(r0)
	if hasSSSE3 {
		if blocks := n &^ 15; blocks > 0 {
			interleave3Bytes(dst[:blocks*3], r0, r1, r2)
			for x := blocks; x < n; x++ {
				d := x * 3
				dst[d] = r0[x]
				dst[d+1] = r1[x]
				dst[d+2] = r2[x]
			}
			return
		}
	}
	interleave3RowsGo(dst, r0, r1, r2)
}
