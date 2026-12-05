// Package dwt53quad runs the cas0 5/3 lifting over four columns at a time on a
// block gathered by waveletcol.ForColumnQuads, in both directions. The HT and
// classic JPEG 2000 engines share it, so neither duplicates the quad loop; the
// four-lane kernels themselves live in j2ksimd.
package dwt53quad

import "github.com/cocosip/go-dicom-codecs/jpeg2000/internal/j2ksimd"

// Inverse53Cas0Quads runs the cas0 inverse lifting on every quad of a block
// gathered by waveletcol.ForColumnQuads. Quad q holds sample y of its four
// columns at block[q*4*height+y*4] and its reconstructed rows land in the
// matching window of out, which the gather scatters back into the image.
//
// Four columns share one instruction group; the caller's scalar line transform
// still serves the cas1 parity, a line of two samples or fewer, and the trailing
// columns of a group, which the gather pads to a full quad.
func Inverse53Cas0Quads(block, out []int32, quads, height int) {
	for q := 0; q < quads; q++ {
		base := q * 4 * height
		j2ksimd.Inverse53Cas0x4(block, base, height, out[base:])
	}
}

// Forward53Cas0Quads runs the cas0 forward lifting on every quad of a block
// gathered by waveletcol.ForColumnQuads. Quad q holds sample y of its four
// columns at block[q*4*height+y*4]; the low-pass coefficients land in the first
// half of the matching window of out and the high-pass ones in the second half,
// which the gather scatters back into the image.
//
// As with the inverse kernel, the caller's scalar line transform still serves
// the cas1 parity, a line of two samples or fewer, and the trailing columns of
// a group, which the gather pads to a full quad.
func Forward53Cas0Quads(block, out []int32, quads, height int) {
	for q := 0; q < quads; q++ {
		base := q * 4 * height
		j2ksimd.Forward53Cas0x4(block, base, height, out[base:])
	}
}
