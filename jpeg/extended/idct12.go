package extended

import "encoding/binary"

// idct12Block applies the integer stb_image inverse DCT to one dequantized
// 12-bit block. int64 intermediates avoid overflow at 12-bit coefficient range.
func idct12Block(coef []int32, out *[64]int32) {
	var ws [64]int64
	idct12FirstPass(coef, &ws)
	for r := 0; r < 8; r++ {
		row := idct12Row(&ws, r)
		copy(out[r*8:r*8+8], row[:])
	}
}

// idct12PlaneBlock transforms one block and writes the clamped 12-bit samples
// straight into the destination rows, skipping rows and columns outside the
// image.
func idct12PlaneBlock(coef []int32, dst []byte, rowOffset, rowStride, maxX, maxY int) {
	if maxX == 8 && maxY == 8 && idct12AVX2Available() {
		idct12AVX2(coef, dst, rowOffset, rowStride)
		return
	}
	var ws [64]int64
	idct12FirstPass(coef, &ws)
	for r := 0; r < maxY; r++ {
		row := idct12Row(&ws, r)
		line := dst[rowOffset+r*rowStride:]
		for x := 0; x < maxX; x++ {
			binary.LittleEndian.PutUint16(line[x*2:], uint16(min(max(row[x], 0), 4095)))
		}
	}
}

// idct12FirstPass applies the column pass of the integer 12-bit inverse DCT.
func idct12FirstPass(coef []int32, ws *[64]int64) {
	for c := 0; c < 8; c++ {
		p2 := int64(coef[2*8+c])
		p3 := int64(coef[6*8+c])
		p1 := (p2 + p3) * 2217
		t2 := p1 + p3*(-7567)
		t3 := p1 + p2*3135

		p2 = int64(coef[0*8+c])
		p3 = int64(coef[4*8+c])
		t0 := (p2 + p3) << 12
		t1 := (p2 - p3) << 12

		x0 := t0 + t3
		x3 := t0 - t3
		x1 := t1 + t2
		x2 := t1 - t2

		t0 = int64(coef[7*8+c])
		t1 = int64(coef[5*8+c])
		t2 = int64(coef[3*8+c])
		t3 = int64(coef[1*8+c])

		p3 = t0 + t2
		p4 := t1 + t3
		p1 = t0 + t3
		p2 = t1 + t2

		p5 := (p3 + p4) * 4816
		t0 *= 1223
		t1 *= 8410
		t2 *= 12586
		t3 *= 6149
		p1 *= -3685
		p2 *= -10497
		p3 *= -8034
		p4 *= -1597

		p3 += p5
		p4 += p5
		t3 += p1 + p4
		t2 += p2 + p3
		t1 += p2 + p4
		t0 += p1 + p3

		x0 += 2048
		x1 += 2048
		x2 += 2048
		x3 += 2048

		ws[0*8+c] = (x0 + t3) >> 12
		ws[7*8+c] = (x0 - t3) >> 12
		ws[1*8+c] = (x1 + t2) >> 12
		ws[6*8+c] = (x1 - t2) >> 12
		ws[2*8+c] = (x2 + t1) >> 12
		ws[5*8+c] = (x2 - t1) >> 12
		ws[3*8+c] = (x3 + t0) >> 12
		ws[4*8+c] = (x3 - t0) >> 12
	}
}

// idct12Row applies the row pass of the integer 12-bit inverse DCT.
func idct12Row(ws *[64]int64, r int) [8]int32 {
	const bias = 16384 + (2048 << 15)

	p2 := ws[r*8+2]
	p3 := ws[r*8+6]
	p1 := (p2 + p3) * 2217
	t2 := p1 + p3*(-7567)
	t3 := p1 + p2*3135

	p2 = ws[r*8+0]
	p3 = ws[r*8+4]
	t0 := (p2 + p3) << 12
	t1 := (p2 - p3) << 12

	x0 := t0 + t3
	x3 := t0 - t3
	x1 := t1 + t2
	x2 := t1 - t2

	t0 = ws[r*8+7]
	t1 = ws[r*8+5]
	t2 = ws[r*8+3]
	t3 = ws[r*8+1]

	p3 = t0 + t2
	p4 := t1 + t3
	p1 = t0 + t3
	p2 = t1 + t2

	p5 := (p3 + p4) * 4816
	t0 *= 1223
	t1 *= 8410
	t2 *= 12586
	t3 *= 6149
	p1 *= -3685
	p2 *= -10497
	p3 *= -8034
	p4 *= -1597

	p3 += p5
	p4 += p5
	t3 += p1 + p4
	t2 += p2 + p3
	t1 += p2 + p4
	t0 += p1 + p3

	x0 += bias
	x1 += bias
	x2 += bias
	x3 += bias

	return [8]int32{
		int32((x0 + t3) >> 15),
		int32((x1 + t2) >> 15),
		int32((x2 + t1) >> 15),
		int32((x3 + t0) >> 15),
		int32((x3 - t0) >> 15),
		int32((x2 - t1) >> 15),
		int32((x1 - t2) >> 15),
		int32((x0 - t3) >> 15),
	}
}
