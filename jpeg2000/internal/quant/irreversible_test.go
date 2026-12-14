package quant

import (
	"math"
	"reflect"
	"testing"
)

func TestIrreversibleQuantizationMatchesNativeSIMDRounding(t *testing.T) {
	coefficient := math.Float32frombits(0x38e37023)
	deltaInv := math.Float32frombits(0x4e0951f0)
	if got := quantizeNativeSIMD(coefficient, deltaInv); got != 62464 {
		t.Fatalf("quantized accepted-range coefficient = %d, want 62464", got)
	}
}

func TestIrreversibleQuantizationUsesPerSubbandQCDState(t *testing.T) {
	coefficients := []float32{
		-0.5, 0.5, -0.5, 0.5,
		0.5, -0.5, 0.5, -0.5,
		-0.5, 0.5, -0.5, 0.5,
		0.5, -0.5, 0.5, -0.5,
	}
	encodedSteps := []uint16{0xb718, 0xb6ea, 0xb6ea, 0xb6bc}
	want := []int32{
		-569105408, 569105408, -287981056, 287981056,
		569105408, -569105408, 287981056, -287981056,
		-287981056, 287981056, -145746512, 145746512,
		287981056, -287981056, 145746512, -145746512,
	}
	subbands := []Subband{
		{Index: 0, Band: 0, Width: 2, Height: 2},
		{Index: 1, Band: 1, OffsetX: 2, Width: 2, Height: 2},
		{Index: 2, Band: 2, OffsetY: 2, Width: 2, Height: 2},
		{Index: 3, Band: 3, OffsetX: 2, OffsetY: 2, Width: 2, Height: 2},
	}

	got := ApplyIrreversibleQuantization(coefficients, 4, subbands, encodedSteps, 1)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("quantized subbands = %v, want %v", got, want)
	}
}
