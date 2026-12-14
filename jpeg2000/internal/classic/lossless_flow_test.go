package classic

import (
	"bytes"
	"encoding/binary"
	"testing"

	"github.com/cocosip/go-dicom-codecs/jpeg2000/internal/classic/t1"
	j2kstream "github.com/cocosip/go-dicom-codecs/jpeg2000/internal/codestream"
	"github.com/cocosip/go-dicom-codecs/jpeg2000/internal/quant"
)

func TestLosslessMultiLayerCODDoesNotEnableTERMALL(t *testing.T) {
	params := DefaultEncodeParams(64, 64, 1, 16, false)
	params.Lossless = true
	params.NumLayers = 8
	params.TargetRatio = 20

	var buf bytes.Buffer
	enc := NewEncoder(params)
	if err := j2kstream.WriteCOD(&buf, enc.header()); err != nil {
		t.Fatalf("WriteCOD failed: %v", err)
	}

	data := buf.Bytes()
	const codeBlockStyleOffset = 12
	if len(data) <= codeBlockStyleOffset {
		t.Fatalf("COD segment too short: %d bytes", len(data))
	}
	if got := data[codeBlockStyleOffset]; got != 0x00 {
		t.Fatalf("classic reference/fo-dicom lossless uses cblksty=0x00, got 0x%02X", got)
	}
}

func TestVersionCOMUsesDefaultComment(t *testing.T) {
	params := DefaultEncodeParams(8, 8, 1, 8, false)
	var buf bytes.Buffer

	enc := NewEncoder(params)
	if err := j2kstream.WriteVersionCOM(&buf, enc.header()); err != nil {
		t.Fatalf("WriteVersionCOM failed: %v", err)
	}

	data := buf.Bytes()
	if len(data) < 6 {
		t.Fatalf("COM marker too short: %d", len(data))
	}
	if marker := binary.BigEndian.Uint16(data[0:2]); marker != 0xff64 {
		t.Fatalf("marker = 0x%04X, want COM", marker)
	}
	if rcom := binary.BigEndian.Uint16(data[4:6]); rcom != 1 {
		t.Fatalf("Rcom = %d, want 1", rcom)
	}
	if got, want := string(data[6:]), DefaultComment(); got != want {
		t.Fatalf("COM = %q, want %q", got, want)
	}
}

func TestLayerBudgetSubtractsMainHeaderBytes(t *testing.T) {
	params := DefaultEncodeParams(852, 1100, 1, 8, false)
	params.NumLayers = 8
	params.LayerRates = []float64{1280, 640, 320, 160, 80, 40, 20, 0}

	enc := NewEncoder(params)
	enc.mainHeaderBytes = 119
	budgets := enc.layerBudgets(1_000_000)

	if got, want := budgets[0], 614.0; got != want {
		t.Fatalf("first layer budget = %.0f, want %.0f", got, want)
	}
}

func TestLossyQCDMatchesFoDicomDefaultSteps(t *testing.T) {
	params := DefaultEncodeParams(852, 1100, 1, 8, false)
	params.Lossless = false
	params.NumLayers = 7
	params.LayerRates = []float64{1280, 640, 320, 160, 80, 40, 20}

	var buf bytes.Buffer
	enc := NewEncoder(params)
	if err := j2kstream.WriteQCD(&buf, enc.header()); err != nil {
		t.Fatalf("WriteQCD failed: %v", err)
	}

	got := buf.Bytes()
	want := []byte{
		0xff, 0x5c, 0x00, 0x23, 0x42,
		0x77, 0x20, 0x76, 0xf0, 0x76, 0xf0, 0x76, 0xc0,
		0x6f, 0x00, 0x6f, 0x00, 0x6e, 0xe0, 0x67, 0x50,
		0x67, 0x50, 0x67, 0x68, 0x50, 0x05, 0x50, 0x05,
		0x50, 0x47, 0x57, 0xd3, 0x57, 0xd3, 0x57, 0x62,
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("QCD = %x, want %x", got, want)
	}
}

func TestLossyDistortionWeightUsesRuntimeStepAndDWTNorm(t *testing.T) {
	params := DefaultEncodeParams(64, 64, 1, 8, false)
	params.Lossless = false
	params.NumLevels = 5
	params.LayerRates = []float64{1280, 640, 320, 160, 80, 40, 20}
	enc := NewEncoder(params)
	blockEnc := enc.newCodeBlockEncoder(64, 64, 0, 4, 1, 6)
	t1Enc, ok := blockEnc.(*t1.Encoder)
	if !ok {
		t.Fatalf("block encoder = %T, want *t1.Encoder", blockEnc)
	}
	data := make([]int32, 64*64)
	data[0] = 1 << t1NMSEDecFracBits
	passes, _, err := t1Enc.EncodeLayered(data, 1, 0, nil, 0x00)
	if err != nil {
		t.Fatalf("EncodeLayered failed: %v", err)
	}
	if len(passes) != 1 {
		t.Fatalf("passes = %d, want 1", len(passes))
	}

	quantParams := quant.CalculateDefaultQuantizationParams(params.NumLevels, params.BitDepth)
	steps := quant.RuntimeQuantizationSteps(quantParams.EncodedSteps, params.NumLevels, params.BitDepth)
	step := steps[subbandIndexForResolutionBand(params.NumLevels, 4, 1)]
	dwtNorm := quant.DWTNorm97(params.NumLevels-4, 1)
	adjustedStep := step / 2 // orientation 1 carries gain 2
	want := (dwtNorm * adjustedStep) * (dwtNorm * adjustedStep)

	if got := passes[0].Distortion; got != want {
		t.Fatalf("distortion = %.12g, want reference weighted MSE %.12g", got, want)
	}
}
