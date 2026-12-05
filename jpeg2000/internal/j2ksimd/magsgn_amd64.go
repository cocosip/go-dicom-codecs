//go:build amd64 && !purego

package j2ksimd

// DecodeMagSgnGroups runs the HTJ2K cleanup pass magnitude decode over the
// pre-unstuffed payload words, eight quads at a time. Every quad of the block
// is decoded: the caller must pass whole 16-column groups, a whole number of
// row pairs, and a field width that fits one four-byte window. out is
// width*height coefficients, states and north are the cleanup pass scratch in
// its [inf, U] and magnitude layout, and plane is the CUP bit-plane. It returns
// zero, or the first U value past the plane-32 limit. The assembly version is
// in magsgn_amd64.s.
func DecodeMagSgnGroups(out []uint32, width int, states []uint16, stride int, words []uint32, end int, north []uint32, height int, plane int32) uint32
