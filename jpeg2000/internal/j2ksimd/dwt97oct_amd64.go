//go:build amd64 && !purego

package j2ksimd

// GatherOctsF32 copies eight-column oct strips of height rows into the
// oct-major block an eight-lane column transform reads:
// dst[o*8*height+y*8+l] = src[y*srcStride+8*o+l]. It walks a whole row of octs
// at once, so each source cache line is read once, and the two 32-byte halves
// of a line move in one instruction each. The assembly version is in
// dwt97oct_amd64.s.
//
//go:noescape
func GatherOctsF32(dst, src []float32, srcStride, octs, height int)

// ScatterOctsF32 writes the oct-major float32 block back into the image
// columns, the mirror of GatherOctsF32. The assembly version is in
// dwt97oct_amd64.s.
//
//go:noescape
func ScatterOctsF32(dst []float32, dstStride int, src []float32, octs, height int)

// Inverse97Cas0x8 runs the cas0 inverse irreversible 9/7 lifting on the eight
// columns of one interleaved oct. block[base+y*8+l] holds the [L | H] sample y
// of lane l, kLow and kHigh scale the low-pass and high-pass samples, and
// tmp[y*8+l] receives the interleaved reconstruction. It is the eight-lane twin
// of Inverse97Cas0x4 and keeps its per-operation float32 rounding. The assembly
// version is in dwt97oct_amd64.s.
//
//go:noescape
func Inverse97Cas0x8(block []float32, base, height int, tmp []float32, kLow, kHigh float32)

// Forward97Cas0x8 runs the cas0 forward irreversible 9/7 lifting on the eight
// columns of one interleaved oct. block[base+y*8+l] holds sample y of lane l
// and the block is used as lifting scratch; out[y*8+l] receives the
// deinterleaved low-pass coefficients followed by the high-pass ones. It is the
// eight-lane twin of Forward97Cas0x4. The assembly version is in
// dwt97oct_amd64.s.
//
//go:noescape
func Forward97Cas0x8(block []float32, base, height int, out []float32)
