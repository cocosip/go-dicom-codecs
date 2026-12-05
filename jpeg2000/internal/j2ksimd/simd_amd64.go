//go:build amd64 && !purego

// Package j2ksimd holds the amd64 assembly kernels the JPEG 2000 codecs share:
// the four-by-four tile transpose, the four-lane cas0 5/3 lifting in both
// directions, the clamped sample packers, and the eight-quad HTJ2K
// cleanup-pass magnitude decode. Each kernel has a pure Go fallback for other
// architectures and for builds with -tags purego.
package j2ksimd

// Transpose4x4 transposes a 4x4 tile: dst[i*dstStride+j] = src[j*srcStride+i].
// The assembly version is in transpose_amd64.s.
func Transpose4x4(dst []int32, dstStride int, src []int32, srcStride int)

// Transpose4x4F32 is the same tile transpose over float32 planes; it moves bit
// patterns only, so the integer kernel applies unchanged.
func Transpose4x4F32(dst []float32, dstStride int, src []float32, srcStride int)

// GatherQuads copies four-column quad strips of height rows into the quad-major
// block a column transform reads: dst[q*4*height+y*4+l] = src[y*srcStride+4*q+l].
// It walks a whole row of quads at once, so each source cache line is read
// once instead of once per quad. The assembly version is in transpose_amd64.s.
func GatherQuads(dst, src []int32, srcStride, quads, height int)

// ScatterQuads writes the quad-major block back into the image columns:
// dst[y*dstStride+4*q+l] = src[q*4*height+y*4+l], one whole row of quads at a
// time. The assembly version is in transpose_amd64.s.
func ScatterQuads(dst []int32, dstStride int, src []int32, quads, height int)

// Inverse53Cas0x4 runs the cas0 inverse 5/3 lifting on the four columns of one
// interleaved quad. block[base+y*4+l] holds sample y of lane l and tmp[y*4+l]
// receives the reconstructed rows. The assembly version is in dwt53_amd64.s.
func Inverse53Cas0x4(block []int32, base, height int, tmp []int32)

// Forward53Cas0x4 runs the cas0 forward 5/3 lifting on the four columns of one
// interleaved quad. block[base+y*4+l] holds sample y of lane l and tmp[y*4+l]
// receives the low-pass coefficients followed by the high-pass ones. The
// assembly version is in fwd53_amd64.s.
func Forward53Cas0x4(block []int32, base, height int, tmp []int32)

// Inverse97Cas0x4 runs the cas0 inverse irreversible 9/7 lifting on the four
// columns of one interleaved quad. block[base+y*4+l] holds the [L | H] sample y
// of lane l, kLow and kHigh scale the low-pass and high-pass samples, and
// tmp[y*4+l] receives the interleaved reconstruction. The two engines differ
// only in the high-pass scale. The assembly version is in dwt97_amd64.s.
func Inverse97Cas0x4(block []float32, base, height int, tmp []float32, kLow, kHigh float32)

// Forward97Cas0x4 runs the cas0 forward irreversible 9/7 lifting on the four
// columns of one interleaved quad. block[base+y*4+l] holds sample y of lane l
// and the block is used as lifting scratch; out[y*4+l] receives the
// deinterleaved low-pass coefficients followed by the high-pass ones. The
// assembly version is in dwt97_amd64.s.
func Forward97Cas0x4(block []float32, base, height int, out []float32)

// GatherQuadsF32 copies four-column quad strips of float32 samples into the
// quad-major block a column transform reads. It moves bit patterns only, so it
// is the int32 kernel with a float32 signature. The assembly version is in
// transpose_amd64.s.
func GatherQuadsF32(dst, src []float32, srcStride, quads, height int)

// ScatterQuadsF32 writes the quad-major float32 block back into the image
// columns, the mirror of GatherQuadsF32. The assembly version is in
// transpose_amd64.s.
func ScatterQuadsF32(dst []float32, dstStride int, src []float32, quads, height int)

// ConvertU16 writes each sample as two little-endian bytes, four at a time,
// after adding add, clamping to [lo, hi] and masking to mask. Clamping into the
// signed range and then masking keeps the bitDepth-bit two's-complement value,
// so one kernel serves signed and unsigned planes; the caller finishes any
// tail. The assembly version is in convert_amd64.s.
func ConvertU16(dst []byte, src []int32, add, lo, hi, mask int32)

// ConvertU8 writes each sample as one byte, four at a time, after adding add
// and clamping to [lo, hi]. The assembly version is in pack_amd64.s.
func ConvertU8(dst []byte, src []int32, add, lo, hi int32)

// InterleaveU8x3 packs three component planes into interleaved RGB bytes, four
// pixels at a time, after adding add and clamping to [lo, hi]. dst must hold
// four bytes per pixel. The assembly version is in pack_amd64.s.
func InterleaveU8x3(dst []byte, c0, c1, c2 []int32, add, lo, hi int32)

// InterleaveU8x4 is InterleaveU8x3 over four components and four bytes per
// pixel. The assembly version is in pack_amd64.s.
func InterleaveU8x4(dst []byte, c0, c1, c2, c3 []int32, add, lo, hi int32)

// InterleaveU8x3RCT is InterleaveU8x3 over the reversible color transform's
// Y/Cb/Cr planes: it reconstructs R/G/B in the register before packing, so the
// decode no longer walks the planes once to undo the transform and again to
// pack them. The assembly version is in pack_amd64.s.
func InterleaveU8x3RCT(dst []byte, y, cb, cr []int32, add, lo, hi int32)

// InterleaveU16x3 packs three component planes into interleaved little-endian
// 16-bit samples, four pixels at a time, after adding add, clamping to [lo, hi]
// and masking to mask. dst must hold six bytes per pixel. The assembly version
// is in pack_amd64.s.
func InterleaveU16x3(dst []byte, c0, c1, c2 []int32, add, lo, hi, mask int32)

// InterleaveU16x4 is InterleaveU16x3 over four components and eight bytes per
// pixel. The assembly version is in pack_amd64.s.
func InterleaveU16x4(dst []byte, c0, c1, c2, c3 []int32, add, lo, hi, mask int32)

// InterleaveU16x3RCT is InterleaveU16x3 over the reversible color transform's
// Y/Cb/Cr planes. The assembly version is in pack_amd64.s.
func InterleaveU16x3RCT(dst []byte, y, cb, cr []int32, add, lo, hi, mask int32)
