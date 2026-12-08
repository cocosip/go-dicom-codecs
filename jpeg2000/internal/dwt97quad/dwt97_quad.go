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
// engine uses the reference's two_invK. A line of two samples or fewer and the cas1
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

// Forward97OctsDst runs the cas0 forward lifting on every oct of a block
// gathered by waveletcol.ForColumnOctsDst. The complete octs of a group are
// lifted in place and their scaled coefficients written straight into the image
// rows: the low-pass coefficients of oct o land at dst[i*dstStride+8*o+l] and
// the high-pass ones at dst[(lowCount+i)*dstStride+8*o+l]. Lifting all the octs
// of the group before any of them is written lets the store walk the rows once
// and fill each row's cache line with every oct it holds, instead of writing one
// 32-byte half of the line per oct in two separate passes over the column.
//
// A group of one to seven padded columns keeps the block kernel for its trailing
// oct, whose [L | H] result lands in spare and is read back by the caller for
// the columns it actually holds.
func Forward97OctsDst(block, spare []float32, octs, height int, dst []float32, dstStride, dstOcts int) {
	if dstOcts == octs {
		j2ksimd.Forward97Cas0x8Dst(block, 0, octs, height, dst, dstStride)
		return
	}
	for o := 0; o < octs; o++ {
		base := o * 8 * height
		if o < dstOcts {
			j2ksimd.Forward97Cas0x8Dst(block, base, 1, height, dst[8*o:], dstStride)
			continue
		}
		j2ksimd.Forward97Cas0x8(block, base, height, spare[base:])
	}
}
