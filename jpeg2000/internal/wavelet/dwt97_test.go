package wavelet

import (
	"math"
	"math/rand/v2"
	"testing"
)

func TestForward97_1DUsesFloat32Arithmetic(t *testing.T) {
	input := []float64{0, 17, 33, 71, 129, 251, 502, 777, 1023}
	got := append([]float64(nil), input...)
	want := referenceForward97_1DFloat32(input, true)

	Forward97_1DWithParity(got, true, Reference97)

	for i := range got {
		if got[i] != float64(want[i]) {
			t.Fatalf("coefficient %d = %.10f, want reference float32 %.10f", i, got[i], want[i])
		}
	}
}

// referenceForward97_1DFloat32 is an independent transcription of the reference's forward
// scalar path, used to pin the merged reference profile.
func referenceForward97_1DFloat32(input []float64, even bool) []float32 {
	data := make([]float32, len(input))
	for i, v := range input {
		data[i] = float32(v)
	}
	width := len(data)
	if width <= 1 {
		return data
	}
	var sn, dn int32
	if even {
		sn = int32((width + 1) >> 1)
		dn = int32(width) - sn
	} else {
		sn = int32(width >> 1)
		dn = int32(width) - sn
	}

	var a, b int32
	if even {
		a = 0
		b = 1
	} else {
		a = 1
		b = 0
	}

	encodeStep2Float32(data, a, b+1, dn, min32(dn, sn-b), float32(alpha97))
	encodeStep2Float32(data, b, a+1, sn, min32(sn, dn-a), float32(beta97))
	encodeStep2Float32(data, a, b+1, dn, min32(dn, sn-b), float32(gamma97))
	encodeStep2Float32(data, b, a+1, sn, min32(sn, dn-a), float32(delta97))

	if a == 0 {
		encodeStep1Float32(data, sn, dn, float32(invK97), float32(K97))
	} else {
		encodeStep1Float32(data, dn, sn, float32(K97), float32(invK97))
	}

	out := make([]float32, len(data))
	if even {
		for i := int32(0); i < sn; i++ {
			out[i] = data[2*i]
		}
		for i := int32(0); i < dn; i++ {
			out[sn+i] = data[2*i+1]
		}
	} else {
		for i := int32(0); i < sn; i++ {
			out[i] = data[2*i+1]
		}
		for i := int32(0); i < dn; i++ {
			out[sn+i] = data[2*i]
		}
	}
	return out
}

func encodeStep2Float32(data []float32, flStart, fwStart, end, m int32, c float32) {
	imax := min32(end, m)
	if imax > 0 {
		fw := fwStart
		fl := flStart
		data[fw-1] = referenceFloat32Add(data[fw-1], referenceFloat32Mul(referenceFloat32Add(data[fl], data[fw]), c))
		fw += 2
		for i := int32(1); i < imax; i++ {
			data[fw-1] = referenceFloat32Add(data[fw-1], referenceFloat32Mul(referenceFloat32Add(data[fw-2], data[fw]), c))
			fw += 2
		}
	}
	if m < end {
		fw := fwStart + 2*m
		data[fw-1] = referenceFloat32Add(data[fw-1], referenceFloat32Mul(referenceFloat32Mul(2, data[fw-2]), c))
	}
}

func referenceFloat32Add(a, b float32) float32 {
	return math.Float32frombits(math.Float32bits(a + b))
}

func referenceFloat32Mul(a, b float32) float32 {
	return math.Float32frombits(math.Float32bits(a * b))
}

func encodeStep1Float32(data []float32, itersC1, itersC2 int32, c1, c2 float32) {
	itersCommon := min32(itersC1, itersC2)
	var i int32
	fw := int32(0)
	for i = 0; i < itersCommon; i++ {
		data[fw] *= c1
		data[fw+1] *= c2
		fw += 2
	}
	if i < itersC1 {
		data[fw] *= c1
	} else if i < itersC2 {
		data[fw+1] *= c2
	}
}

func TestInverse97_1DMatchesReferenceDecode(t *testing.T) {
	tests := []struct {
		name string
		data []float32
		even bool
	}{
		{"Even size 2", []float32{2, 3}, true},
		{"Even size 5", []float32{1.25, -2.5, 3.75, -4.5, 5.25}, true},
		{"Odd size 5", []float32{1.25, -2.5, 3.75, -4.5, 5.25}, false},
		{"Even size 8", []float32{-7, -3, 0, 2, 5, 9, 13, 17}, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := append([]float32(nil), tt.data...)
			want := inverse97_1DFloat32(tt.data, tt.even)

			Inverse97_1DFloat32WithParity(got, tt.even, Reference97)

			for i := range got {
				if got[i] != want[i] {
					t.Fatalf("sample %d = %.10f, want reference %.10f", i, got[i], want[i])
				}
			}
		})
	}
}

func TestInverse97_1DWrapperUsesReferenceDecode(t *testing.T) {
	input := []float64{1.25, -2.5, 3.75, -4.5, 5.25}
	got := append([]float64(nil), input...)
	want32 := inverse97_1DFloat32([]float32{1.25, -2.5, 3.75, -4.5, 5.25}, false)

	Inverse97_1DWithParity(got, false, Reference97)

	for i := range got {
		if got[i] != float64(want32[i]) {
			t.Fatalf("sample %d = %.10f, want wrapper to expose reference %.10f", i, got[i], want32[i])
		}
	}
}

func TestInverseMultilevel97MatchesReferenceDecode(t *testing.T) {
	width, height := 4, 3
	input := []float32{
		1, 2, 3, 4,
		5, 6, 7, 8,
		9, 10, 11, 12,
	}
	got := append([]float32(nil), input...)
	want := append([]float32(nil), input...)

	inverse97_2DFloat32(want, width, height, width, false, true)
	InverseMultilevel97Float32WithParity(got, width, height, 1, 1, 0, Reference97)

	for i := range got {
		if got[i] != want[i] {
			t.Fatalf("sample %d = %.10f, want reference %.10f", i, got[i], want[i])
		}
	}
}

func inverse97_1DFloat32(input []float32, even bool) []float32 {
	data := append([]float32(nil), input...)
	width := len(data)
	if width <= 1 {
		return data
	}
	var sn, dn int32
	if even {
		sn = int32((width + 1) >> 1)
		dn = int32(width) - sn
	} else {
		sn = int32(width >> 1)
		dn = int32(width) - sn
	}

	var a, b int32
	if even {
		a = 0
		b = 1
	} else {
		a = 1
		b = 0
	}

	interleaveHFloat32(data, dn, sn, even)
	decodeStep1Float32(data, a, sn, float32(K97))
	decodeStep1Float32(data, b, dn, float32(twoInvK97))
	decodeStep2Float32(data, b, a+1, sn, min32(sn, dn-a), float32(-delta97))
	decodeStep2Float32(data, a, b+1, dn, min32(dn, sn-b), float32(-gamma97))
	decodeStep2Float32(data, b, a+1, sn, min32(sn, dn-a), float32(-beta97))
	decodeStep2Float32(data, a, b+1, dn, min32(dn, sn-b), float32(-alpha97))
	return data
}

func inverse97_2DFloat32(data []float32, width, height, stride int, evenRow, evenCol bool) {
	if width > 1 {
		row := make([]float32, width)
		for y := 0; y < height; y++ {
			for x := 0; x < width; x++ {
				row[x] = data[y*stride+x]
			}
			row = inverse97_1DFloat32(row, evenRow)
			for x := 0; x < width; x++ {
				data[y*stride+x] = row[x]
			}
		}
	}

	if height > 1 {
		col := make([]float32, height)
		for x := 0; x < width; x++ {
			for y := 0; y < height; y++ {
				col[y] = data[y*stride+x]
			}
			col = inverse97_1DFloat32(col, evenCol)
			for y := 0; y < height; y++ {
				data[y*stride+x] = col[y]
			}
		}
	}
}

func interleaveHFloat32(data []float32, dn, sn int32, even bool) {
	tmp := make([]float32, int(dn+sn))
	if even {
		for i := int32(0); i < sn; i++ {
			tmp[2*i] = data[i]
		}
		for i := int32(0); i < dn; i++ {
			tmp[2*i+1] = data[sn+i]
		}
	} else {
		for i := int32(0); i < sn; i++ {
			tmp[2*i+1] = data[i]
		}
		for i := int32(0); i < dn; i++ {
			tmp[2*i] = data[sn+i]
		}
	}
	copy(data, tmp)
}

func decodeStep1Float32(data []float32, start, end int32, c float32) {
	for i := int32(0); i < end; i++ {
		data[start+2*i] *= c
	}
}

func decodeStep2Float32(data []float32, flStart, fwStart, end, m int32, c float32) {
	imax := min32(end, m)
	if imax > 0 {
		fw := fwStart
		fl := flStart
		data[fw-1] = referenceFloat32Add(data[fw-1], referenceFloat32Mul(referenceFloat32Add(data[fl], data[fw]), c))
		fw += 2
		for i := int32(1); i < imax; i++ {
			data[fw-1] = referenceFloat32Add(data[fw-1], referenceFloat32Mul(referenceFloat32Add(data[fw-2], data[fw]), c))
			fw += 2
		}
	}
	if m < end {
		fw := fwStart + 2*m
		data[fw-1] = referenceFloat32Add(data[fw-1], referenceFloat32Mul(referenceFloat32Mul(2, data[fw-2]), c))
	}
}

// TestReference97ProfileMatchesReferenceLineTransforms sweeps every short width
// and both parities so the shared line transform keeps the classic engine's
// exact bits, including the widths where the two engines' edge rules differ.
func TestReference97ProfileMatchesReferenceLineTransforms(t *testing.T) {
	rng := rand.New(rand.NewPCG(97, 21))
	for width := 0; width <= 33; width++ {
		for _, even := range []bool{true, false} {
			src := make([]float32, width)
			for i := range src {
				src[i] = (rng.Float32()*2 - 1) * 4096
			}

			wantForward := referenceForward97_1DFloat32(float64s(src), even)
			gotForward := append([]float32(nil), src...)
			Forward97_1DFloat32WithParity(gotForward, even, Reference97)
			if len(gotForward) != len(wantForward) {
				t.Fatalf("forward width %d even %v: length = %d, want %d",
					width, even, len(gotForward), len(wantForward))
			}
			for i := range wantForward {
				if math.Float32bits(gotForward[i]) != math.Float32bits(wantForward[i]) {
					t.Fatalf("forward width %d even %v: sample %d = %08x, want %08x",
						width, even, i, math.Float32bits(gotForward[i]), math.Float32bits(wantForward[i]))
				}
			}

			wantInverse := inverse97_1DFloat32(src, even)
			gotInverse := append([]float32(nil), src...)
			Inverse97_1DFloat32WithParity(gotInverse, even, Reference97)
			for i := range wantInverse {
				if math.Float32bits(gotInverse[i]) != math.Float32bits(wantInverse[i]) {
					t.Fatalf("inverse width %d even %v: sample %d = %08x, want %08x",
						width, even, i, math.Float32bits(gotInverse[i]), math.Float32bits(wantInverse[i]))
				}
			}
		}
	}
}

func float64s(values []float32) []float64 {
	out := make([]float64, len(values))
	for i, v := range values {
		out[i] = float64(v)
	}
	return out
}

// TestSubbandEnergy97 tests that energy is concentrated in LL subband
func TestSubbandEnergy97(t *testing.T) {
	width, height := 32, 32
	size := width * height

	// Create smooth gradient image
	data := make([]float64, size)
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			data[y*width+x] = float64(x+y) / 2.0
		}
	}

	// Forward transform
	Forward97_2D(data, width, height, width, Reference97)

	// Calculate energy in each subband
	nL := (width + 1) / 2
	mL := (height + 1) / 2

	energyLL := 0.0
	energyHL := 0.0
	energyLH := 0.0
	energyHH := 0.0

	// LL subband (top-left)
	for y := 0; y < mL; y++ {
		for x := 0; x < nL; x++ {
			val := data[y*width+x]
			energyLL += val * val
		}
	}

	// HL subband (top-right)
	for y := 0; y < mL; y++ {
		for x := nL; x < width; x++ {
			val := data[y*width+x]
			energyHL += val * val
		}
	}

	// LH subband (bottom-left)
	for y := mL; y < height; y++ {
		for x := 0; x < nL; x++ {
			val := data[y*width+x]
			energyLH += val * val
		}
	}

	// HH subband (bottom-right)
	for y := mL; y < height; y++ {
		for x := nL; x < width; x++ {
			val := data[y*width+x]
			energyHH += val * val
		}
	}

	totalEnergy := energyLL + energyHL + energyLH + energyHH

	// For smooth images, most energy should be in LL
	llRatio := energyLL / totalEnergy

	if llRatio < 0.95 {
		t.Logf("LL energy ratio: %.4f", llRatio)
		t.Logf("Energies - LL: %.2f, HL: %.2f, LH: %.2f, HH: %.2f",
			energyLL, energyHL, energyLH, energyHH)
	}

	// At least some energy concentration expected
	if llRatio < 0.5 {
		t.Errorf("LL energy ratio too low: %.4f (expected > 0.5)", llRatio)
	}
}

// TestEdgeCases97 tests edge cases for 9/7 transform
func TestEdgeCases97(t *testing.T) {
	t.Run("Size 1 reference", func(t *testing.T) {
		data := []float64{42.5}
		Forward97_1D(data, Reference97)
		// Size 1 should remain unchanged
		if data[0] != 42.5 {
			t.Errorf("Size 1 changed: got %f, want 42.5", data[0])
		}
	})

	t.Run("Size 1 HT engine odd origin", func(t *testing.T) {
		data := []float32{0.375}
		Forward97_1DFloat32WithParity(data, false, HT97)
		if bits := math.Float32bits(data[0]); bits != 0x3f400000 {
			t.Errorf("HT engine single-sample forward bits = %08x, want 0x3f400000", bits)
		}
	})

	t.Run("Size 2 reference", func(t *testing.T) {
		data := []float64{10.5, 20.5}
		want := inverse97_1DFloat32([]float32{10.5, 20.5}, true)

		Inverse97_1D(data, Reference97)

		for i := range data {
			if data[i] != float64(want[i]) {
				t.Errorf("reference decode mismatch at %d: got %f, want %f",
					i, data[i], want[i])
			}
		}
	})

	t.Run("Size 2 HT engine", func(t *testing.T) {
		data := []float32{10.5, 20.5}
		want := []uint32{0x3e7fffe0, 0x41a60001}

		Inverse97_1DFloat32WithParity(data, true, HT97)

		for i := range data {
			if bits := math.Float32bits(data[i]); bits != want[i] {
				t.Errorf("HT engine decode bits at %d: got %08x, want %08x",
					i, bits, want[i])
			}
		}
	})

	t.Run("All zeros", func(t *testing.T) {
		data := make([]float64, 16)
		Forward97_1D(data, Reference97)

		// All zeros should remain zeros
		for i, v := range data {
			if math.Abs(v) > 1e-10 {
				t.Errorf("Zero preservation failed at %d: got %f", i, v)
			}
		}
	})

	t.Run("Constant signal", func(t *testing.T) {
		data := make([]float64, 16)
		for i := range data {
			data[i] = 100.5
		}

		Forward97_1D(data, Reference97)

		// The 9/7 path operates on float32 samples. ARM64 rounding can leave
		// residuals slightly above 1e-6 for a constant signal.
		nL := (len(data) + 1) / 2
		for i := nL; i < len(data); i++ {
			if math.Abs(data[i]) > 1e-5 {
				t.Errorf("High-pass coefficient should be near zero: got %f", data[i])
			}
		}
	})
}

// TestConversionFunctions tests int32 <-> float64 conversion
func TestConversionFunctions(t *testing.T) {
	t.Run("Int32 to Float64", func(t *testing.T) {
		input := []int32{-100, -1, 0, 1, 100, 1000}
		output := ConvertInt32ToFloat64(input)

		if len(output) != len(input) {
			t.Fatalf("Length mismatch: got %d, want %d", len(output), len(input))
		}

		for i := range input {
			expected := float64(input[i])
			if output[i] != expected {
				t.Errorf("Conversion failed at %d: got %f, want %f",
					i, output[i], expected)
			}
		}
	})

	t.Run("Float64 to Int32", func(t *testing.T) {
		input := []float64{-100.7, -1.4, 0.0, 1.5, 100.3, 1000.8}
		expected := []int32{-101, -1, 0, 2, 100, 1001}

		output := ConvertFloat64ToInt32(input)

		if len(output) != len(input) {
			t.Fatalf("Length mismatch: got %d, want %d", len(output), len(input))
		}

		for i := range input {
			if output[i] != expected[i] {
				t.Errorf("Conversion failed at %d: got %d, want %d",
					i, output[i], expected[i])
			}
		}
	})

	t.Run("Round trip", func(t *testing.T) {
		original := []int32{-50, -10, 0, 10, 50, 100}
		float := ConvertInt32ToFloat64(original)
		result := ConvertFloat64ToInt32(float)

		for i := range original {
			if result[i] != original[i] {
				t.Errorf("Round trip failed at %d: got %d, want %d",
					i, result[i], original[i])
			}
		}
	})
}

// TestLossyNature97 tests that the irreversible decode path is lossy and
// deterministic when converted back to integer samples.
func TestLossyNature97(t *testing.T) {
	width, height := 32, 32
	size := width * height

	// Create int32 test data
	original := make([]int32, size)
	for i := range original {
		original[i] = int32(i % 256)
	}

	data := ConvertInt32ToFloat32(original)

	ForwardMultilevel97Float32WithParity(data, width, height, 2, 0, 0, Reference97)
	InverseMultilevel97Float32WithParity(data, width, height, 2, 0, 0, Reference97)

	result := ConvertFloat32ToInt32(data, 0)

	// Calculate error
	differences := 0
	maxError := int32(0)
	for i := range original {
		diff := result[i] - original[i]
		if diff < 0 {
			diff = -diff
		}
		if diff > 0 {
			differences++
		}
		if diff > maxError {
			maxError = diff
		}
	}

	t.Logf("Pixels with differences: %d / %d", differences, size)
	t.Logf("Max error: %d", maxError)

	if differences == 0 {
		t.Fatal("expected irreversible 9/7 decode path to lose information")
	}
	if maxError == 0 {
		t.Fatal("expected non-zero maximum error")
	}
}

// Benchmark97_1D benchmarks 1D forward transform
func Benchmark97_1D(b *testing.B) {
	sizes := []int{64, 256, 1024}

	for _, size := range sizes {
		b.Run("", func(b *testing.B) {
			data := make([]float64, size)
			for i := range data {
				data[i] = float64(i % 100)
			}

			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				Forward97_1D(data, Reference97)
			}
		})
	}
}

// Benchmark97_2D benchmarks 2D forward transform
func Benchmark97_2D(b *testing.B) {
	tests := []struct {
		width  int
		height int
	}{
		{64, 64},
		{256, 256},
		{512, 512},
	}

	for _, tt := range tests {
		b.Run("", func(b *testing.B) {
			size := tt.width * tt.height
			data := make([]float64, size)
			for i := range data {
				data[i] = float64(i % 100)
			}

			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				Forward97_2D(data, tt.width, tt.height, tt.width, Reference97)
			}
		})
	}
}
