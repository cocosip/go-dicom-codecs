package t1

import "testing"

func TestLayeredEncodeDoesNotTerminateAtLayerBoundariesWhenCblkStyleIsZero(t *testing.T) {
	data := make([]int32, 64)
	for i := range data {
		data[i] = int32((i % 31) + 1)
	}

	enc := NewT1Encoder(8, 8, 0)
	passes, _, err := enc.EncodeLayered(data, 13, 0, []int{1, 13}, 0x00)
	if err != nil {
		t.Fatalf("EncodeLayered failed: %v", err)
	}
	if len(passes) < 2 {
		t.Fatalf("expected multiple passes, got %d", len(passes))
	}
	if passes[0].Terminated {
		t.Fatalf("reference cblksty=0 must not terminate pass 0 just because it is a layer boundary")
	}
	if !passes[len(passes)-1].Terminated {
		t.Fatalf("reference cblksty=0 must still terminate the final cleanup pass")
	}
}

func TestLayeredDistortionUsesNMSEReductionLookup(t *testing.T) {
	enc := NewT1Encoder(1, 1, 0)
	passes, _, err := enc.EncodeLayered([]int32{1}, 1, 0, nil, 0x00)
	if err != nil {
		t.Fatalf("EncodeLayered failed: %v", err)
	}
	if len(passes) != 1 {
		t.Fatalf("expected one pass, got %d", len(passes))
	}

	const want = 8192.0 // reference lut_nmsedec_sig0[1 << T1_NMSEDEC_FRACBITS]
	if passes[0].Distortion != want {
		t.Fatalf("distortion = %v, want reference nmsedec-derived %v", passes[0].Distortion, want)
	}
}

func TestLayeredDistortionUsesNativeWeightedMSEOperationOrder(t *testing.T) {
	enc := NewT1Encoder(1, 1, 0)
	enc.SetNMSEDecFractionalBits(6)
	enc.SetDistortionParameters(1.805, 2.022, 0.8671875, 1)

	passes, _, err := enc.EncodeLayered([]int32{1 << 6}, 1, 0, nil, 0x00)
	if err != nil {
		t.Fatalf("EncodeLayered failed: %v", err)
	}
	if len(passes) != 1 {
		t.Fatalf("passes = %d, want 1", len(passes))
	}

	// Match t1_getwmsedec: w1 * w2 * stepsize * 2^bpno, then square.
	mctNorm := float64(1.805)
	dwtNorm := float64(2.022)
	stepSize := float64(0.8671875)
	wmsedec := mctNorm * dwtNorm * (stepSize / float64(2))
	want := wmsedec * (wmsedec * 8192.0 / 8192.0)
	if got := passes[0].Distortion; got != want {
		t.Fatalf("distortion = %.17g, want reference operation order %.17g", got, want)
	}
}

func TestLayeredAllZeroBlockHasNoPasses(t *testing.T) {
	enc := NewT1Encoder(4, 4, 0)
	passes, data, err := enc.EncodeLayered(make([]int32, 16), 1, 0, nil, 0x00)
	if err != nil {
		t.Fatalf("EncodeLayered failed: %v", err)
	}
	if len(passes) != 0 {
		t.Fatalf("all-zero block passes = %d, want 0 like reference", len(passes))
	}
	if len(data) != 0 {
		t.Fatalf("all-zero block data length = %d, want 0", len(data))
	}
}

func TestLayeredSubFractionalCoefficientHasNoPasses(t *testing.T) {
	enc := NewT1Encoder(1, 1, 0)
	enc.SetNMSEDecFractionalBits(6)

	passes, data, err := enc.EncodeLayered([]int32{38}, 1, 0, nil, 0x00)
	if err != nil {
		t.Fatalf("EncodeLayered failed: %v", err)
	}
	if len(passes) != 0 {
		t.Fatalf("pass count = %d, want 0 for a coefficient below 1<<6", len(passes))
	}
	if len(data) != 0 {
		t.Fatalf("data length = %d, want 0", len(data))
	}
}
