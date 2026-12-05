//go:build amd64 && !purego

package j2ksimd

// UnpackMagSgn turns the sign-magnitude words of one HTJ2K cleanup block into
// the signed coefficients the inverse transform reads: the magnitude is
// (v & 0x7FFFFFFF) >> shift and the sign in bit 31 negates it.
//
// dst and src must have the same length and must not overlap. The assembly
// version is in cleanup_decode_amd64.s.
//
//go:noescape
func UnpackMagSgn(dst []int32, src []uint32, shift int)
