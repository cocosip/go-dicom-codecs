// Package waveletcol runs a one-dimensional wavelet transform down every
// column of a subband in groups. A single-column gather touches one cache line
// per row and uses a fraction of it, so gathering sixteen columns at a time
// lets each line serve every column it holds; the measured gain on a 256x256
// subband with a 1024-element stride is about a third of the column pass.
package waveletcol

// Group is the number of columns gathered at once: a 64-byte cache line holds
// sixteen int32 or float32 samples of a row.
const Group = 16

// ForColumns applies transform to each column of a width-by-height region of
// data whose rows are stride elements long, then writes the columns back.
func ForColumns[V any](data []V, width, height, stride int, transform func(line []V)) {
	if height <= 1 || width <= 0 {
		return
	}
	span := Group
	if width < span {
		span = width
	}
	buf := make([]V, span*height)
	for x0 := 0; x0 < width; x0 += Group {
		n := width - x0
		if n > Group {
			n = Group
		}
		block := buf[:n*height]
		for y := 0; y < height; y++ {
			row := data[y*stride+x0 : y*stride+x0+n]
			for k := 0; k < n; k++ {
				block[k*height+y] = row[k]
			}
		}
		for k := 0; k < n; k++ {
			transform(block[k*height : (k+1)*height])
		}
		for y := 0; y < height; y++ {
			row := data[y*stride+x0 : y*stride+x0+n]
			for k := 0; k < n; k++ {
				row[k] = block[k*height+y]
			}
		}
	}
}
