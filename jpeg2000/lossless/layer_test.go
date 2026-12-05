package lossless

import (
	"bytes"
	"context"
	"testing"

	codecHelpers "github.com/cocosip/go-dicom-codecs/codec"
	codestream "github.com/cocosip/go-dicom-codecs/jpeg2000/internal/common/codestream"
	"github.com/cocosip/go-dicom/pkg/dicom/codec"
	pixel "github.com/cocosip/go-dicom/pkg/dicom/pixel"
)

// TestLosslessDefaultIsSingleLayerLosslessCodestream pins the Lossless profile
// shape: one quality layer, reversible 5/3, no quantization, and no encoder
// rate ladder. The DICOM Lossless Only transfer syntax requires the reversible
// transform and no quantization; the reference encoder also emits one layer.
func TestLosslessDefaultIsSingleLayerLosslessCodestream(t *testing.T) {
	const width, height = 64, 64
	frameInfo := &codec.FrameInfo{
		Width:  width,
		Height: height,

		SamplesPerPixel: 1, BitDepth: pixel.BitDepth{BitsAllocated: 16, BitsStored: 12, HighBit: 11, IsSigned: pixel.Representation(0).IsSigned()}, PixelRepresentation: pixel.Representation(0), PlanarConfiguration: pixel.PlanarConfiguration(0), PhotometricInterpretation: *pixel.MustParsePhotometricInterpretation("MONOCHROME2"),
	}
	pixels := make([]byte, width*height*2)
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			v := uint16((x*13 + y*29 + x*y*3) & 0x0fff)
			pixels[2*(y*width+x)] = byte(v)
			pixels[2*(y*width+x)+1] = byte(v >> 8)
		}
	}

	src := codecHelpers.NewTestPixelData(frameInfo)
	if err := src.AddFrame(context.Background(), pixels); err != nil {
		t.Fatal(err)
	}
	encoded := codecHelpers.NewTestPixelData(frameInfo)
	if err := NewCodec().Encode(context.Background(), src, encoded, nil); err != nil {
		t.Fatal(err)
	}
	codestreamBytes, err := encoded.Frame(context.Background(), 0)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := codestream.NewParser(codestreamBytes).Parse()
	if err != nil {
		t.Fatalf("parse codestream: %v", err)
	}
	if parsed.COD == nil || parsed.QCD == nil {
		t.Fatal("codestream is missing COD or QCD")
	}
	if got := parsed.COD.NumberOfLayers; got != 1 {
		t.Errorf("COD layers = %d, want 1", got)
	}
	if got := parsed.COD.Transformation; got != 1 {
		t.Errorf("COD transformation = %d, want 1 (reversible 5/3)", got)
	}
	if got := parsed.QCD.QuantizationType(); got != 0 {
		t.Errorf("QCD quantization type = %d, want 0 (none)", got)
	}

	decoded := codecHelpers.NewTestPixelData(frameInfo)
	if err := NewCodec().Decode(context.Background(), encoded, decoded, nil); err != nil {
		t.Fatal(err)
	}
	got, err := decoded.Frame(context.Background(), 0)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, pixels) {
		t.Fatal("lossless round trip changed the pixel bytes")
	}
}
