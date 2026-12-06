// Package waveletcol runs a one-dimensional wavelet transform down every
// column of a subband in groups. A single-column gather touches one cache line
// per row and uses a fraction of it, so gathering sixteen columns at a time
// lets each line serve every column it holds; the measured gain on a 256x256
// subband with a 1024-element stride is about a third of the column pass.
package waveletcol

import (
	"github.com/cocosip/go-dicom-codecs/jpeg2000/internal/j2ksimd"
	"github.com/cocosip/go-dicom-codecs/jpeg2000/internal/planepool"
)

// group is the number of columns gathered at once: a 64-byte cache line holds
// sixteen int32 or float32 samples of a row.
const group = 16

// ForColumnsBlock gathers each group of columns into a column-major block of n
// times height elements, hands the whole block to transform, then writes the
// columns back. A transform that needs several columns at once, either to fill
// a SIMD lane or to work on an interleaved layout, uses this entry point.
func ForColumnsBlock[V any](data []V, width, height, stride int, transform func(block []V, n, height int)) {
	if height <= 1 || width <= 0 {
		return
	}
	span := group
	if width < span {
		span = width
	}
	buf, release := acquireBlock[V](span * height)
	defer release()
	for x0 := 0; x0 < width; x0 += group {
		n := width - x0
		if n > group {
			n = group
		}
		block := buf[:n*height]
		// The integer and float32 planes both use the tile transpose; any other
		// element type keeps the straightforward loop.
		if b32, ok := any(block).([]int32); ok {
			d32 := any(data).([]int32)
			gatherTiles(b32, d32, x0, n, height, stride, j2ksimd.Transpose4x4)
			transform(block, n, height)
			scatterTiles(b32, d32, x0, n, height, stride, j2ksimd.Transpose4x4)
			continue
		}
		if bf, ok := any(block).([]float32); ok {
			df := any(data).([]float32)
			gatherTiles(bf, df, x0, n, height, stride, j2ksimd.Transpose4x4F32)
			transform(block, n, height)
			scatterTiles(bf, df, x0, n, height, stride, j2ksimd.Transpose4x4F32)
			continue
		}
		for y := 0; y < height; y++ {
			row := data[y*stride+x0 : y*stride+x0+n]
			for k := 0; k < n; k++ {
				block[k*height+y] = row[k]
			}
		}
		transform(block, n, height)
		for y := 0; y < height; y++ {
			row := data[y*stride+x0 : y*stride+x0+n]
			for k := 0; k < n; k++ {
				row[k] = block[k*height+y]
			}
		}
	}
}

// ForColumnQuads gathers each group of columns into a block of four-column
// quads and hands the block, plus a scratch of the same shape for its result,
// to transform. Sample y of the four columns of quad q sits at
// block[q*4*height+y*4+l], so a transform loads one sample across four columns
// with one MOVOU and stores its output the same way. A whole row of quads is
// gathered in one pass, so the sixteen contiguous columns of a source row share
// one cache-line read instead of one pass per quad. The
// result has to land in the scratch because the lifting reads a sample after it
// has emitted the row that would overwrite it. A trailing group of one to three
// columns still occupies a full quad: its unused lanes are zeroed on the way in
// and its results are dropped on the way out.
func ForColumnQuads[V any](data []V, width, height, stride int, transform func(block, out []V, quads, height int)) {
	if height <= 1 || width <= 0 {
		return
	}
	span := group
	if width < span {
		span = width
	}
	size := ((span + 3) >> 2) * 4 * height
	buf, release := acquireBlock[V](2 * size)
	defer release()
	for x0 := 0; x0 < width; x0 += group {
		n := width - x0
		if n > group {
			n = group
		}
		quads := (n + 3) >> 2
		block := buf[:quads*4*height]
		out := buf[quads*4*height : 2*quads*4*height]
		whole := n &^ 3
		// A whole row of quads moves together, so each cache line of the image
		// row is read once and each quad block's line written once.
		if whole > 0 {
			switch d := any(data).(type) {
			case []int32:
				j2ksimd.GatherQuads(any(block).([]int32), d[x0:], stride, whole>>2, height)
			case []float32:
				j2ksimd.GatherQuadsF32(any(block).([]float32), d[x0:], stride, whole>>2, height)
			default:
				for y := 0; y < height; y++ {
					for q := 0; q < whole>>2; q++ {
						copy(block[q*4*height+y*4:q*4*height+y*4+4],
							data[y*stride+x0+q*4:y*stride+x0+q*4+4])
					}
				}
			}
		}
		if whole < n {
			for y := 0; y < height; y++ {
				quad := block[whole*height+y*4:][:4]
				copy(quad, data[y*stride+x0+whole:y*stride+x0+n])
				clear(quad[n-whole:])
			}
		}
		transform(block, out, quads, height)
		if whole > 0 {
			switch d := any(data).(type) {
			case []int32:
				j2ksimd.ScatterQuads(d[x0:], stride, any(out).([]int32), whole>>2, height)
			case []float32:
				j2ksimd.ScatterQuadsF32(d[x0:], stride, any(out).([]float32), whole>>2, height)
			default:
				for y := 0; y < height; y++ {
					for q := 0; q < whole>>2; q++ {
						copy(data[y*stride+x0+q*4:y*stride+x0+q*4+4],
							out[q*4*height+y*4:q*4*height+y*4+4])
					}
				}
			}
		}
		if whole < n {
			for y := 0; y < height; y++ {
				at := whole*height + y*4
				copy(data[y*stride+x0+whole:y*stride+x0+n], out[at:])
			}
		}
	}
}

// ForColumnOcts gathers each group of columns into a block of eight-column octs
// and hands the block, plus a scratch of the same shape for its result, to
// transform. Sample y of the eight columns of oct o sits at
// block[o*8*height+y*8+l], so a transform loads one sample across eight columns
// with one 32-byte load. A whole row of octs is gathered in one pass, so the
// sixteen contiguous columns of a source row are one 64-byte cache line. As
// with ForColumnQuads the result has to land in the scratch because the lifting
// reads a sample after it has emitted the row that would overwrite it. A
// trailing group of one to seven columns still occupies a full oct: its unused
// lanes are zeroed on the way in and its results are dropped on the way out.
func ForColumnOcts(data []float32, width, height, stride int, transform func(block, out []float32, octs, height int)) {
	if height <= 1 || width <= 0 {
		return
	}
	span := group
	if width < span {
		span = width
	}
	size := ((span + 7) >> 3) * 8 * height
	buf := planepool.AcquireFloatDirty(2 * size)
	defer planepool.ReleaseFloat(buf)
	for x0 := 0; x0 < width; x0 += group {
		n := width - x0
		if n > group {
			n = group
		}
		octs := (n + 7) >> 3
		whole := n &^ 7
		block := buf[:octs*8*height]
		out := buf[octs*8*height : 2*octs*8*height]
		gatherOcts(block, data, x0, n, whole, height, stride)
		transform(block, out, octs, height)
		scatterOcts(data, out, x0, n, whole, height, stride)
	}
}

// ForColumnOctsDst is the fused twin of ForColumnOcts for a transform that can
// write its result rows itself. It gathers the same oct blocks, then hands the
// transform the image slice at the group's first column, the row stride and the
// number of complete octs, so each complete oct's samples go straight to the
// image instead of to a result block that is scattered afterwards. Only the
// trailing oct of a group of one to seven padded columns still goes through the
// dense result block (spare) that the caller copies back column by column.
func ForColumnOctsDst(data []float32, width, height, stride int, transform func(block, spare []float32, octs, height int, dst []float32, dstStride, dstOcts int)) {
	if height <= 1 || width <= 0 {
		return
	}
	span := group
	if width < span {
		span = width
	}
	size := ((span + 7) >> 3) * 8 * height
	buf := planepool.AcquireFloatDirty(2 * size)
	defer planepool.ReleaseFloat(buf)
	for x0 := 0; x0 < width; x0 += group {
		n := width - x0
		if n > group {
			n = group
		}
		octs := (n + 7) >> 3
		whole := n &^ 7
		block := buf[:octs*8*height]
		spare := buf[octs*8*height : 2*octs*8*height]
		gatherOcts(block, data, x0, n, whole, height, stride)
		transform(block, spare, octs, height, data[x0:], stride, whole>>3)
		if whole < n {
			scatterPartial(data, spare, x0, n, whole, height, stride)
		}
	}
}

// gatherOcts fills a group's oct blocks from the image rows. The sixteen
// contiguous columns of a source row are one 64-byte cache line, so a whole row
// of octs moves in one pass; the trailing columns of a group occupy a full oct
// whose unused lanes are zeroed.
func gatherOcts(block, data []float32, x0, n, whole, height, stride int) {
	if whole > 0 {
		j2ksimd.GatherOctsF32(block, data[x0:], stride, whole>>3, height)
	}
	if whole < n {
		for y := 0; y < height; y++ {
			oct := block[whole*height+y*8:][:8]
			copy(oct, data[y*stride+x0+whole:y*stride+x0+n])
			clear(oct[n-whole:])
		}
	}
}

// scatterOcts writes a group's result block back into the image rows.
func scatterOcts(data, out []float32, x0, n, whole, height, stride int) {
	if whole > 0 {
		j2ksimd.ScatterOctsF32(data[x0:], stride, out, whole>>3, height)
	}
	if whole < n {
		scatterPartial(data, out, x0, n, whole, height, stride)
	}
}

// scatterPartial copies the columns of a padded trailing oct that the image
// actually holds.
func scatterPartial(data, out []float32, x0, n, whole, height, stride int) {
	for y := 0; y < height; y++ {
		copy(data[y*stride+x0+whole:y*stride+x0+n], out[whole*height+y*8:])
	}
}

// ForColumns applies transform to each column of a width-by-height region of
// data whose rows are stride elements long, then writes the columns back.
func ForColumns[V any](data []V, width, height, stride int, transform func(line []V)) {
	ForColumnsBlock(data, width, height, stride, func(block []V, n, height int) {
		for k := 0; k < n; k++ {
			transform(block[k*height : (k+1)*height])
		}
	})
}

// gatherColumns copies n columns of data into a column-major block, moving four
// columns and four rows at a time so the tile transpose does sixteen samples per
// kernel call instead of one per element.
func gatherTiles[V any](block, data []V, x0, n, height, stride int, tile func(dst []V, dstStride int, src []V, srcStride int)) {
	y0 := 0
	for ; y0+4 <= height; y0 += 4 {
		k0 := 0
		for ; k0+4 <= n; k0 += 4 {
			tile(block[k0*height+y0:], height, data[y0*stride+x0+k0:], stride)
		}
		for ; k0 < n; k0++ {
			for j := 0; j < 4; j++ {
				block[k0*height+y0+j] = data[(y0+j)*stride+x0+k0]
			}
		}
	}
	for ; y0 < height; y0++ {
		row := data[y0*stride+x0 : y0*stride+x0+n]
		for k := 0; k < n; k++ {
			block[k*height+y0] = row[k]
		}
	}
}

// scatterColumns writes the column-major block back into the image columns.
func scatterTiles[V any](block, data []V, x0, n, height, stride int, tile func(dst []V, dstStride int, src []V, srcStride int)) {
	y0 := 0
	for ; y0+4 <= height; y0 += 4 {
		k0 := 0
		for ; k0+4 <= n; k0 += 4 {
			tile(data[y0*stride+x0+k0:], stride, block[k0*height+y0:], height)
		}
		for ; k0 < n; k0++ {
			for j := 0; j < 4; j++ {
				data[(y0+j)*stride+x0+k0] = block[k0*height+y0+j]
			}
		}
	}
	for ; y0 < height; y0++ {
		row := data[y0*stride+x0 : y0*stride+x0+n]
		for k := 0; k < n; k++ {
			row[k] = block[k*height+y0]
		}
	}
}

// acquireBlock borrows the transpose scratch from the pool that matches the
// element type. The gather writes every element the transform reads, so the
// block does not have to arrive cleared.
func acquireBlock[V any](n int) ([]V, func()) {
	switch any(*new(V)).(type) {
	case int32:
		p := planepool.AcquireDirty(n)
		return any(p).([]V), func() { planepool.Release(p) }
	case float32:
		p := planepool.AcquireFloatDirty(n)
		return any(p).([]V), func() { planepool.ReleaseFloat(p) }
	}
	return make([]V, n), func() {}
}
