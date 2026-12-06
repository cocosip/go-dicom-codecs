//go:build amd64 && !purego

package j2ksimd

// codeblockWords8 runs the sign/magnitude transform eight samples at a time
// over whole groups only. The assembly version is in fillwords_amd64.s.
//
//go:noescape
func codeblockWords8(dst []uint32, data []int32, shift uint, maxVal *uint32)

// CodeblockWords writes the sign/magnitude words of one code block and folds
// the OR of their magnitudes into maxVal, eight samples at a time. shift is the
// left shift applied to every magnitude; the reversible cleanup pass passes
// 31-kmax and the irreversible one passes zero, so one kernel serves both.
//
// The magnitude of the most negative int32 is itself, in the kernel and in the
// straight-line form alike, so the two agree on every input.
func CodeblockWords(dst []uint32, data []int32, shift uint, maxVal *uint32) {
	n := len(data)
	if len(dst) < n {
		n = len(dst)
	}
	var or uint32
	cut := 0
	if n >= 8 && hasAVX2 {
		cut = n &^ 7
		codeblockWords8(dst[:cut], data[:cut], shift, &or)
	}
	for i := cut; i < n; i++ {
		v := data[i]
		sign := uint32(0)
		if v < 0 {
			sign = 0x80000000
			v = -v
		}
		val := uint32(v) << shift
		dst[i] = sign | val
		or |= val
	}
	*maxVal = or
}
