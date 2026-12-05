package lossless

import (
	dicomcodec "github.com/cocosip/go-dicom/pkg/dicom/codec"
	pixel "github.com/cocosip/go-dicom/pkg/dicom/pixel"
	"testing"
)

func TestNewLosslessParametersMatchesDefaults(t *testing.T) {
	params := NewLosslessParameters()

	if params.Rate != 0 {
		t.Fatalf("Rate = %d, want 0", params.Rate)
	}
	if params.AppendLosslessLayer {
		t.Fatal("AppendLosslessLayer = true, want false")
	}
	if params.NumLayers != 1 {
		t.Fatalf("NumLayers = %d, want 1", params.NumLayers)
	}
	if params.TargetRatio != 0 {
		t.Fatalf("TargetRatio = %v, want 0", params.TargetRatio)
	}
	if params.UsePCRDOpt {
		t.Fatal("UsePCRDOpt = true, want false")
	}
}

func TestConfigureLosslessEncodeParamsDefaultsToSingleLayer(t *testing.T) {
	codec := NewCodec()
	params := NewLosslessParameters()
	frameInfo := &dicomcodec.FrameInfo{
		Width:  256,
		Height: 256,

		SamplesPerPixel: 1, BitDepth: pixel.BitDepth{BitsAllocated: 16, BitsStored: 12, HighBit: 11, IsSigned: pixel.Representation(0).IsSigned()}, PixelRepresentation: pixel.Representation(0), PlanarConfiguration: pixel.PlanarConfiguration(0), PhotometricInterpretation: *pixel.MustParsePhotometricInterpretation("MONOCHROME2"),
	}

	encParams := codec.configureLosslessEncodeParams(*frameInfo, params)

	if encParams.NumLayers != 1 {
		t.Fatalf("NumLayers = %d, want 1", encParams.NumLayers)
	}
	if encParams.TargetRatio != 0 {
		t.Fatalf("TargetRatio = %v, want 0", encParams.TargetRatio)
	}
	if encParams.UsePCRDOpt {
		t.Fatal("UsePCRDOpt = true, want false")
	}
	if len(encParams.LayerRates) != 0 {
		t.Fatalf("LayerRates = %v, want none", encParams.LayerRates)
	}
	if encParams.AppendLosslessLayer {
		t.Fatal("AppendLosslessLayer = true, want false")
	}
}

func TestConfigureLosslessEncodeParamsExpandsLayers(t *testing.T) {
	codec := NewCodec()
	params := NewLosslessParameters()
	params.Rate = 20
	params.AppendLosslessLayer = true
	frameInfo := &dicomcodec.FrameInfo{
		Width:  852,
		Height: 1100,

		SamplesPerPixel: 1, BitDepth: pixel.BitDepth{BitsAllocated: 8, BitsStored: 8, HighBit: 0, IsSigned: pixel.Representation(0).IsSigned()}, PixelRepresentation: pixel.Representation(0), PlanarConfiguration: pixel.PlanarConfiguration(0), PhotometricInterpretation: *pixel.MustParsePhotometricInterpretation("MONOCHROME2"),
	}

	encParams := codec.configureLosslessEncodeParams(*frameInfo, params)

	if encParams.TargetRatio != 20 {
		t.Fatalf("TargetRatio = %v, want 20", encParams.TargetRatio)
	}
	if !encParams.UsePCRDOpt {
		t.Fatal("UsePCRDOpt = false, want true")
	}
	if !encParams.AppendLosslessLayer {
		t.Fatal("AppendLosslessLayer = false, want true")
	}
	if encParams.NumLayers != 8 {
		t.Fatalf("NumLayers = %d, want 8", encParams.NumLayers)
	}
	wantLayerRates := []float64{1280, 640, 320, 160, 80, 40, 20, 0}
	if len(encParams.LayerRates) != len(wantLayerRates) {
		t.Fatalf("LayerRates len = %d, want %d (%v)", len(encParams.LayerRates), len(wantLayerRates), encParams.LayerRates)
	}
	for i := range wantLayerRates {
		if encParams.LayerRates[i] != wantLayerRates[i] {
			t.Fatalf("LayerRates[%d] = %v, want %v (all %v)", i, encParams.LayerRates[i], wantLayerRates[i], encParams.LayerRates)
		}
	}
}

func TestConfigureLosslessEncodeParamsScalesFinalRateForStoredBits(t *testing.T) {
	codec := NewCodec()
	params := NewLosslessParameters()
	params.Rate = 20
	params.AppendLosslessLayer = true
	frameInfo := &dicomcodec.FrameInfo{
		Width:  288,
		Height: 288,

		SamplesPerPixel: 1, BitDepth: pixel.BitDepth{BitsAllocated: 16, BitsStored: 12, HighBit: 0, IsSigned: pixel.Representation(0).IsSigned()}, PixelRepresentation: pixel.Representation(0), PlanarConfiguration: pixel.PlanarConfiguration(0), PhotometricInterpretation: *pixel.MustParsePhotometricInterpretation("MONOCHROME2"),
	}

	encParams := codec.configureLosslessEncodeParams(*frameInfo, params)

	if encParams.TargetRatio != 15 {
		t.Fatalf("TargetRatio = %v, want 15", encParams.TargetRatio)
	}
	wantLayerRates := []float64{1280, 640, 320, 160, 80, 40, 15, 0}
	if len(encParams.LayerRates) != len(wantLayerRates) {
		t.Fatalf("LayerRates len = %d, want %d (%v)", len(encParams.LayerRates), len(wantLayerRates), encParams.LayerRates)
	}
	for i := range wantLayerRates {
		if encParams.LayerRates[i] != wantLayerRates[i] {
			t.Fatalf("LayerRates[%d] = %v, want %v (all %v)", i, encParams.LayerRates[i], wantLayerRates[i], encParams.LayerRates)
		}
	}
}
