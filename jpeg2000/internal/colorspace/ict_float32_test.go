package colorspace

import (
	"math"
	"testing"
)

// openJPEGReferenceInverseICT is an independent transcription of
// opj_mct_decode_real's scalar loop. It shares no helper with the production
// code and rounds every float32 operation separately, the way the C source
// does, so a fused multiply-add cannot hide a difference.
func openJPEGReferenceInverseICT(y, cb, cr float32) (r, g, b float32) {
	const (
		vr float32 = 1.402
		gu float32 = 0.34413
		gv float32 = 0.71414
		bu float32 = 1.772
	)
	crTimesR := ref32Mul(cr, vr)
	r = ref32Add(y, crTimesR)
	cbTimesGu := ref32Mul(cb, gu)
	crTimesGv := ref32Mul(cr, gv)
	g = ref32Sub(ref32Sub(y, cbTimesGu), crTimesGv)
	cbTimesBu := ref32Mul(cb, bu)
	b = ref32Add(y, cbTimesBu)
	return
}

func ref32Add(a, b float32) float32 { return math.Float32frombits(math.Float32bits(a + b)) }
func ref32Sub(a, b float32) float32 { return math.Float32frombits(math.Float32bits(a - b)) }
func ref32Mul(a, b float32) float32 { return math.Float32frombits(math.Float32bits(a * b)) }

func TestICTInverseFloat32MatchesOpenJPEG(t *testing.T) {
	tests := []struct {
		y, cb, cr           float32
		rBits, gBits, bBits uint32
	}{
		{0, 0, 0, 0x00000000, 0x00000000, 0x00000000},
		{12.25, -3.5, 7.75, 0x41b8ec8b, 0x40fd6f94, 0x40c18938},
		{-97.5, 42.25, -13.125, 0xc2e7cd70, 0xc2cd5533, 0xc1b51064},
		{100, 0.5, -0.5, 0x42c69917, 0x42c85eb9, 0x42c9c5a2},
		{2047.5, -2047.5, 2047.25, 0x4599adf4, 0x44a142a9, 0xc4c59570},
		{-0.5, 0.5, -0.5, 0xbf99ba5e, 0xbea14707, 0x3ec5a1ca},
		{255.25, 128.125, -64.625, 0x4324a550, 0x4380a7a2, 0x43f124cc},
	}

	for _, tt := range tests {
		gotR, gotG, gotB := ICTInverseFloat32OpenJPEG(tt.y, tt.cb, tt.cr)
		wantR, wantG, wantB := openJPEGReferenceInverseICT(tt.y, tt.cb, tt.cr)

		if math.Float32bits(gotR) != math.Float32bits(wantR) ||
			math.Float32bits(gotG) != math.Float32bits(wantG) ||
			math.Float32bits(gotB) != math.Float32bits(wantB) {
			t.Fatalf("ICTInverseFloat32(%v, %v, %v) = %08x %08x %08x, want %08x %08x %08x",
				tt.y, tt.cb, tt.cr,
				math.Float32bits(gotR), math.Float32bits(gotG), math.Float32bits(gotB),
				math.Float32bits(wantR), math.Float32bits(wantG), math.Float32bits(wantB))
		}
		// Pin the exact bits so an accidental change to the helpers or the
		// operation order is caught even if the reference above is edited.
		if math.Float32bits(gotR) != tt.rBits || math.Float32bits(gotG) != tt.gBits || math.Float32bits(gotB) != tt.bBits {
			t.Fatalf("ICTInverseFloat32(%v, %v, %v) = %08x %08x %08x, want pinned %08x %08x %08x",
				tt.y, tt.cb, tt.cr,
				math.Float32bits(gotR), math.Float32bits(gotG), math.Float32bits(gotB),
				tt.rBits, tt.gBits, tt.bBits)
		}
	}
}

func TestApplyInverseICTToFloatComponentsInPlace(t *testing.T) {
	y := []float32{12.25, -97.5, 100}
	cb := []float32{-3.5, 42.25, 0.5}
	cr := []float32{7.75, -13.125, -0.5}

	wantR := make([]float32, len(y))
	wantG := make([]float32, len(y))
	wantB := make([]float32, len(y))
	for i := range y {
		wantR[i], wantG[i], wantB[i] = openJPEGReferenceInverseICT(y[i], cb[i], cr[i])
	}

	ApplyInverseICTToFloatComponents(y, cb, cr)

	for i := range y {
		if y[i] != wantR[i] || cb[i] != wantG[i] || cr[i] != wantB[i] {
			t.Fatalf("sample %d = %v %v %v, want %v %v %v", i, y[i], cb[i], cr[i], wantR[i], wantG[i], wantB[i])
		}
	}
}
