package extended

import (
	"encoding/binary"
	"testing"

	"context"
	codecHelpers "github.com/cocosip/go-dicom-codecs/codec"
	dicomcodec "github.com/cocosip/go-dicom/pkg/dicom/codec"
	pixel "github.com/cocosip/go-dicom/pkg/dicom/pixel"
)

func benchmarkPixelData(b *testing.B, width, height uint16) (*codecHelpers.TestPixelData, *dicomcodec.FrameInfo, int64) {
	b.Helper()

	pixels := make([]byte, int(width)*int(height))
	for i := range pixels {
		pixels[i] = byte(i*31 + i/257)
	}
	frameInfo := &dicomcodec.FrameInfo{
		Width:  width,
		Height: height,

		SamplesPerPixel: 1, BitDepth: pixel.BitDepth{BitsAllocated: 8, BitsStored: 8, HighBit: 7, IsSigned: pixel.Representation(0).IsSigned()}, PixelRepresentation: pixel.Representation(0), PlanarConfiguration: pixel.PlanarConfiguration(0), PhotometricInterpretation: *pixel.MustParsePhotometricInterpretation(photometricMonochrome2),
	}
	src := codecHelpers.NewTestPixelData(frameInfo)
	if err := src.AddFrame(context.Background(), pixels); err != nil {
		b.Fatal(err)
	}
	return src, frameInfo, int64(len(pixels))
}

func BenchmarkCodecEncode(b *testing.B) {
	src, frameInfo, rawBytes := benchmarkPixelData(b, 512, 512)
	c := NewExtendedCodec(8, 85)

	b.ReportAllocs()
	b.SetBytes(rawBytes)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		dst := codecHelpers.NewTestPixelData(frameInfo)
		if err := c.Encode(context.Background(), src, dst, nil); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkCodecDecode(b *testing.B) {
	src, frameInfo, rawBytes := benchmarkPixelData(b, 512, 512)
	c := NewExtendedCodec(8, 85)
	encoded := codecHelpers.NewTestPixelData(frameInfo)
	if err := c.Encode(context.Background(), src, encoded, nil); err != nil {
		b.Fatal(err)
	}

	b.ReportAllocs()
	b.SetBytes(rawBytes)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		dst := codecHelpers.NewTestPixelData(frameInfo)
		if err := c.Decode(context.Background(), encoded, dst, nil); err != nil {
			b.Fatal(err)
		}
	}
}

func benchmarkPixelData12(b *testing.B, width, height uint16) (*codecHelpers.TestPixelData, *dicomcodec.FrameInfo, int64) {
	b.Helper()

	pixels := make([]byte, int(width)*int(height)*2)
	for i := 0; i < int(width)*int(height); i++ {
		binary.LittleEndian.PutUint16(pixels[i*2:], uint16((i*37)%4096))
	}
	frameInfo := &dicomcodec.FrameInfo{
		Width:           width,
		Height:          height,
		SamplesPerPixel: 1,
		BitDepth:        pixel.BitDepth{BitsAllocated: 16, BitsStored: 12, HighBit: 11, IsSigned: pixel.Representation(0).IsSigned()},

		PixelRepresentation:       pixel.Representation(0),
		PlanarConfiguration:       pixel.PlanarConfiguration(0),
		PhotometricInterpretation: *pixel.MustParsePhotometricInterpretation(photometricMonochrome2),
	}
	src := codecHelpers.NewTestPixelData(frameInfo)
	if err := src.AddFrame(context.Background(), pixels); err != nil {
		b.Fatal(err)
	}
	return src, frameInfo, int64(len(pixels))
}

func BenchmarkCodecDecode12(b *testing.B) {
	src, frameInfo, rawBytes := benchmarkPixelData12(b, 512, 512)
	c := NewExtendedCodec(12, 85)
	encoded := codecHelpers.NewTestPixelData(frameInfo)
	if err := c.Encode(context.Background(), src, encoded, nil); err != nil {
		b.Fatal(err)
	}

	b.ReportAllocs()
	b.SetBytes(rawBytes)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		dst := codecHelpers.NewTestPixelData(frameInfo)
		if err := c.Decode(context.Background(), encoded, dst, nil); err != nil {
			b.Fatal(err)
		}
	}
}
