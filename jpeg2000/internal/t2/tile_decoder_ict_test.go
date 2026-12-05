package t2

import (
	"math"
	"testing"

	"github.com/cocosip/go-dicom-codecs/jpeg2000/internal/common/codestream"
)

// referenceInverseICT mirrors OpenJPEG's opj_mct_decode_real scalar loop. It is
// written independently of the production code and rounds every float32
// operation on its own, as the C source does.
func referenceInverseICT(y, cb, cr float32) (r, g, b float32) {
	const (
		vr float32 = 1.402
		gu float32 = 0.34413
		gv float32 = 0.71414
		bu float32 = 1.772
	)
	r = refAdd32(y, refMul32(cr, vr))
	g = refSub32(refSub32(y, refMul32(cb, gu)), refMul32(cr, gv))
	b = refAdd32(y, refMul32(cb, bu))
	return
}

func refAdd32(a, b float32) float32 { return math.Float32frombits(math.Float32bits(a + b)) }
func refSub32(a, b float32) float32 { return math.Float32frombits(math.Float32bits(a - b)) }
func refMul32(a, b float32) float32 { return math.Float32frombits(math.Float32bits(a * b)) }

// TestFinalizeIrreversibleSamplesRoundsOnceAfterICT pins the exact integer
// output of the irreversible finalisation for a synthetic plane: OpenJPEG runs
// the inverse ICT on float32 samples (opj_tcd_mct_decode) and rounds once
// afterwards (opj_tcd_dc_level_shift_decode). Rounding each component before
// the ICT, which is what the decoder used to do, changes the pixels.
func TestFinalizeIrreversibleSamplesRoundsOnceAfterICT(t *testing.T) {
	const width, height = 4, 3
	n := width * height

	y := make([]float32, n)
	cb := make([]float32, n)
	cr := make([]float32, n)
	for i := 0; i < n; i++ {
		y[i] = float32(i)/4 - 3 // -3 .. -0.25
		cb[i] = float32((i*5)%11) - 5.5
		cr[i] = 2.75 - float32(i)/2
	}

	want := make([][]int32, 3)
	for c := range want {
		want[c] = make([]int32, n)
	}
	for i := 0; i < n; i++ {
		r, g, b := referenceInverseICT(y[i], cb[i], cr[i])
		want[0][i] = int32(math.RoundToEven(float64(r)))
		want[1][i] = int32(math.RoundToEven(float64(g)))
		want[2][i] = int32(math.RoundToEven(float64(b)))
	}

	td := &TileDecoder{
		cod: &codestream.CODSegment{Transformation: 0, MultipleComponentTransform: 1},
		components: []*ComponentDecoder{
			{width: width, height: height, floatSamples: append([]float32(nil), y...)},
			{width: width, height: height, floatSamples: append([]float32(nil), cb...)},
			{width: width, height: height, floatSamples: append([]float32(nil), cr...)},
		},
		standardMCT: true,
	}

	got := td.finalizeIrreversibleSamples(classicFloatSamples(td))
	if !td.StandardMCTApplied() {
		t.Fatal("the standard inverse ICT was not reported as applied")
	}
	if len(got) != 3 {
		t.Fatalf("got %d components, want 3", len(got))
	}
	for c := range want {
		for i := range want[c] {
			if got[c][i] != want[c][i] {
				t.Fatalf("component %d sample %d = %d, want OpenJPEG %d", c, i, got[c][i], want[c][i])
			}
		}
	}

	// Spot-check the first pixel: y=-3, cb=-5.5, cr=2.75. The float path gives
	// B=-13; rounding cb and cr first would give B=-14.
	if got[0][0] != 1 || got[1][0] != -3 || got[2][0] != -13 {
		t.Fatalf("first pixel = (%d, %d, %d), want (1, -3, -13)", got[0][0], got[1][0], got[2][0])
	}
}

// TestFinalizeIrreversibleSamplesLeavesCustomMCTAlone checks that a custom MCT,
// which the codec applies on integers afterwards, disables the built-in ICT.
func TestFinalizeIrreversibleSamplesLeavesCustomMCTAlone(t *testing.T) {
	const n = 2
	y := []float32{1.25, -2.5}
	cb := []float32{0.5, 1.5}
	cr := []float32{-0.5, 2.5}

	td := &TileDecoder{
		cod: &codestream.CODSegment{Transformation: 0, MultipleComponentTransform: 1},
		components: []*ComponentDecoder{
			{width: n, height: 1, floatSamples: append([]float32(nil), y...)},
			{width: n, height: 1, floatSamples: append([]float32(nil), cb...)},
			{width: n, height: 1, floatSamples: append([]float32(nil), cr...)},
		},
		standardMCT: false,
	}

	got := td.finalizeIrreversibleSamples(classicFloatSamples(td))
	if td.StandardMCTApplied() {
		t.Fatal("the standard inverse ICT must not run when a custom MCT is present")
	}
	for i := 0; i < n; i++ {
		if got[0][i] != int32(math.RoundToEven(float64(y[i]))) ||
			got[1][i] != int32(math.RoundToEven(float64(cb[i]))) ||
			got[2][i] != int32(math.RoundToEven(float64(cr[i]))) {
			t.Fatalf("sample %d = (%d, %d, %d), want the untransformed components",
				i, got[0][i], got[1][i], got[2][i])
		}
	}
}

// classicFloatSamples gathers the float planes the way Decode does before the
// irreversible finalisation.
func classicFloatSamples(td *TileDecoder) [][]float32 {
	floats := make([][]float32, len(td.components))
	for i, comp := range td.components {
		floats[i] = comp.floatSamples
	}
	return floats
}
