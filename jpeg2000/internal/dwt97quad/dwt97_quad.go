// Package dwt97quad runs the cas0 irreversible 9/7 lifting over four or eight
// columns at a time on a block gathered by waveletcol, in both directions. The
// HT and classic JPEG 2000 engines share it, so neither duplicates the group
// loop; the four-lane and eight-lane kernels themselves live in j2ksimd.
package dwt97quad

import "github.com/cocosip/go-dicom-codecs/jpeg2000/internal/j2ksimd"

// Inverse97Quads runs the cas0 inverse lifting on every quad of a block
// gathered by waveletcol.ForColumnQuads. Quad q holds the [L | H] samples of
// sample y of its four columns at block[q*4*height+y*4]; the kernel interleaves
// and scales them (kLow on the low-pass samples, kHigh on the high-pass ones)
// and its reconstruction lands in the matching window of out, which the gather
// scatters back into the image.
//
// The engines differ only in the high-pass scale: HT uses 1/K and the classic
// engine uses OpenJPEG's two_invK. A line of two samples or fewer and the cas1
// parity stay on the caller's scalar line transform, and the gather pads the
// trailing columns of a group to a full quad.
func Inverse97Quads(block, out []float32, quads, height int, kLow, kHigh float32) {
	for q := 0; q < quads; q++ {
		base := q * 4 * height
		j2ksimd.Inverse97Cas0x4(block, base, height, out[base:], kLow, kHigh)
	}
}

// Forward97Quads runs the cas0 forward lifting on every quad of a block
// gathered by waveletcol.ForColumnQuads. Quad q holds sample y of its four
// columns at block[q*4*height+y*4]; the block doubles as lifting scratch and the
// low-pass coefficients followed by the high-pass ones land in the matching
// window of out, which the gather scatters back into the image.
//
// As with the inverse kernel, the caller's scalar line transform still serves
// the cas1 parity, a line of two samples or fewer, and the trailing columns of a
// group, which the gather pads to a full quad.
func Forward97Quads(block, out []float32, quads, height int) {
	for q := 0; q < quads; q++ {
		base := q * 4 * height
		j2ksimd.Forward97Cas0x4(block, base, height, out[base:])
	}
}

// Inverse97Octs runs the cas0 inverse lifting on every oct of a block gathered
// by waveletcol.ForColumnOcts. Oct o holds the [L | H] samples of sample y of
// its eight columns at block[o*8*height+y*8+l]; the kernel interleaves and
// scales them (kLow on the low-pass samples, kHigh on the high-pass ones) and
// its reconstruction lands in the matching window of out, which the gather
// scatters back into the image.
//
// It is the eight-lane twin of Inverse97Quads: a line of two samples or fewer
// and the cas1 parity stay on the caller's scalar line transform, and the
// gather pads the trailing columns of a group to a full oct.
func Inverse97Octs(block, out []float32, octs, height int, kLow, kHigh float32) {
	for o := 0; o < octs; o++ {
		base := o * 8 * height
		j2ksimd.Inverse97Cas0x8(block, base, height, out[base:], kLow, kHigh)
	}
}

// Forward97Octs runs the cas0 forward lifting on every oct of a block gathered
// by waveletcol.ForColumnOcts. Oct o holds sample y of its eight columns at
// block[o*8*height+y*8+l]; the block doubles as lifting scratch and the low-pass
// coefficients followed by the high-pass ones land in the matching window of
// out, which the gather scatters back into the image.
func Forward97Octs(block, out []float32, octs, height int) {
	for o := 0; o < octs; o++ {
		base := o * 8 * height
		j2ksimd.Forward97Cas0x8(block, base, height, out[base:])
	}
}
