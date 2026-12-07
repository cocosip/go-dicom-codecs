package baseline

import "testing"

// TestDecodeOddWidth422 decodes a synthetic 257x255, 4:2:2 Baseline frame whose
// eight-pixel block columns each hold one constant value. The width is not a
// multiple of 16, so the last MCU carries a padding luma block past the image
// edge, filled from the rightmost column. The component plane must cover that
// whole MCU row or the padding block wraps into the first eight samples of the
// next row and replaces block column zero with the right-edge value. The frame
// is generated in the test, so no fixture is needed.
func TestDecodeOddWidth422(t *testing.T) {
	const width, height = 257, 255
	// Block column zero is 16 and the right-edge block column is 144: a wrap
	// lands 128 steps away, far outside the tolerance below.
	blockValue := func(x int) int { return 16 + 4*(x/8) }
	source := make([]byte, width*height*3)
	for y := 0; y < height; y++ {
		row := source[y*width*3:]
		for x := 0; x < width; x++ {
			value := byte(blockValue(x))
			row[x*3], row[x*3+1], row[x*3+2] = value, value, value
		}
	}

	encoded, err := EncodeWithOptions(source, width, height, 3, 90, Options{})
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	pixels, gotWidth, gotHeight, components, err := Decode(encoded)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if gotWidth != width || gotHeight != height || components != 3 {
		t.Fatalf("decoded geometry %dx%d/%d components, want %dx%d/3",
			gotWidth, gotHeight, components, width, height)
	}

	const tolerance = 2 // flat blocks survive the transform to within rounding
	for y := 0; y < height; y++ {
		row := pixels[y*width*3:]
		for x := 0; x < width; x++ {
			want := blockValue(x)
			for c := 0; c < 3; c++ {
				if diff := int(row[x*3+c]) - want; diff > tolerance || diff < -tolerance {
					t.Fatalf("pixel (%d,%d) channel %d = %d, want %d±%d (padding block wrapping into the next row?)",
						x, y, c, row[x*3+c], want, tolerance)
				}
			}
		}
	}
}
