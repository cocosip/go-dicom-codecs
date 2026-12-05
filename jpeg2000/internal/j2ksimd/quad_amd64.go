//go:build amd64 && !purego

package j2ksimd

// PrepareQuadPair derives the significance mask, per-quad maximum exponents and
// residual magnitudes of two horizontally adjacent HTJ2K cleanup quads from the
// sign-magnitude coefficient words. cb[top+i] and cb[below+i] are the four
// columns of the upper and lower row. shift is the bit-plane shift 31-Kmax.
// eQ and s receive eight int32 lanes in quad-major order [TL,BL,TR,BR] per quad.
//
// The result packs rho0 in bits 0..3, rho1 in bits 4..7, the first quad's
// exponent maximum in bits 8..15 and the second's in bits 16..23. It must only
// be called with four valid columns in both rows.
//
// The assembly version is in quad_amd64.s.
//
//go:noescape
func PrepareQuadPair(cb []uint32, top, below, shift int, eQ []int32, s []uint32) uint32
