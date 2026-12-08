package extended

import (
	"encoding/binary"
	"unsafe"

	"github.com/cocosip/go-dicom-codecs/jpeg/standard"
)

// idct12PlaneBlock transforms one block and writes the clamped 12-bit samples
// straight into the destination rows, skipping rows and columns outside the
// image. The decode path needs the JPEG reference's integer transform bit for bit, so it
// uses the same islow code as the 8-bit decoder.
func idct12PlaneBlock(coef []int32, dst []byte, rowOffset, rowStride, maxX, maxY int) {
	if maxX == 8 && maxY == 8 {
		// Interior blocks write straight into the plane, so the kernel's own
		// byte stores are the only copy.
		elemStride := rowStride / 2
		block := unsafe.Slice((*uint16)(unsafe.Pointer(&dst[rowOffset])), 7*elemStride+8)
		standard.IDCT12(coef, block, elemStride)
		return
	}
	var block [64]uint16
	standard.IDCT12(coef, block[:], 8)
	for r := 0; r < maxY; r++ {
		line := dst[rowOffset+r*rowStride:]
		for x := 0; x < maxX; x++ {
			binary.LittleEndian.PutUint16(line[x*2:], block[r*8+x])
		}
	}
}
