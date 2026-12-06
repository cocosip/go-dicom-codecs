package quant

import (
	"math"
	"reflect"
	"testing"
)

func TestIrreversibleSubbandToCodeblockVectors(t *testing.T) {
	state := irreversibleSubbandState(0xb718, 1, 0)
	if state.kmax != 22 {
		t.Fatalf("Kmax = %d, want 22", state.kmax)
	}
	if bits := math.Float32bits(state.delta); bits != 0x30718000 {
		t.Fatalf("delta bits = %08x, want 30718000", bits)
	}
	if bits := math.Float32bits(state.deltaInv); bits != 0x4e87af70 {
		t.Fatalf("delta_inv bits = %08x, want 4e87af70", bits)
	}

	coefficients := []float32{-0.5, -0.125, 0, 0.125, 0.49609375}
	wantQuantized := []int32{-569105408, -142276352, 0, 142276352, 564659264}
	if got := quantizeIrreversible(coefficients, state.deltaInv); !reflect.DeepEqual(got, wantQuantized) {
		t.Fatalf("quantized coefficients = %v, want %v", got, wantQuantized)
	}
	want := []uint32{0xa1ebdc00, 0x887af700, 0, 0x087af700, 0x21a80440}
	if got := irreversibleCodeblockWords(coefficients, state.deltaInv); !reflect.DeepEqual(got, want) {
		t.Fatalf("code-block words = %08x, want %08x", got, want)
	}
}

func TestIrreversibleQuantizationMatchesNativeSIMDRounding(t *testing.T) {
	coefficient := math.Float32frombits(0x38e37023)
	deltaInv := math.Float32frombits(0x4e0951f0)
	want := []int32{62464}

	if got := quantizeIrreversible([]float32{coefficient}, deltaInv); !reflect.DeepEqual(got, want) {
		t.Fatalf("quantized accepted-range coefficient = %v, want %v", got, want)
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
