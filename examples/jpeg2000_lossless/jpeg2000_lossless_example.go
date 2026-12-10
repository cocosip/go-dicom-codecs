// Package main provides examples for using the JPEG 2000 lossless codec.
package main

import (
	"fmt"

	codecHelpers "github.com/cocosip/go-dicom-codecs/codec"
	_ "github.com/cocosip/go-dicom-codecs/jpeg2000/lossless"
	"github.com/cocosip/go-dicom/pkg/dicom/codec"
	pixel "github.com/cocosip/go-dicom/pkg/dicom/pixel"
	"github.com/cocosip/go-dicom/pkg/dicom/transfer"
)

func main() {
	fmt.Println("=== JPEG 2000 Lossless Codec Usage Example ===")

	// Example 1: Registry-based usage
	fmt.Println("Example 1: Registry-based decoding (JPEG 2000 Lossless)")
	registryUsageExample()
	fmt.Println()

	// Example 2: Codec information
	fmt.Println("Example 2: Codec information")
	codecInfoExample()
	fmt.Println()
}

func registryUsageExample() {
	// Get codec from registry
	// The codec is automatically registered via init() when the package is imported
	registry := codec.GlobalRegistry()
	j2kCodec, exists := registry.Lookup(transfer.JPEG2000Lossless)
	if !exists {
		fmt.Println("JPEG 2000 Lossless codec not found in registry")
		return
	}

	fmt.Printf("Retrieved codec: %s\n", j2kCodec.Name())
	fmt.Printf("Transfer Syntax UID: %s\n", j2kCodec.TransferSyntax().UID().UID())
	fmt.Println()

	// Note: Actual decoding requires valid JPEG 2000 compressed data
	// This example demonstrates the API usage pattern

	// In a real scenario, you would:
	// 1. Load JPEG 2000 compressed pixel data from a DICOM file
	// 2. Create source PixelData with compressed data and metadata
	// 3. Decode to get uncompressed pixel data

	fmt.Println("Example workflow:")
	fmt.Println("  1. Import package: _ \"github.com/cocosip/go-dicom-codecs/jpeg2000/lossless\"")
	fmt.Println("  2. Get codec: registry.Lookup(transfer.JPEG2000Lossless)")
	fmt.Println("  3. Create src PixelData with compressed JPEG 2000 data")
	fmt.Println("  4. Call codec.Decode(context.Background(), src, dst, nil)")
	fmt.Println("  5. dst receives the frames as a codec.FrameSink")
	fmt.Println()

	// Example structure (with placeholder data)
	frameInfo := &codec.FrameInfo{
		Width:  512,
		Height: 512,

		SamplesPerPixel: 1, BitDepth: pixel.BitDepth{BitsAllocated: 16, BitsStored: 12, HighBit: 11, IsSigned: pixel.Representation(0).IsSigned()}, PixelRepresentation: pixel.Representation(0), PlanarConfiguration: pixel.PlanarConfiguration(0), PhotometricInterpretation: *pixel.MustParsePhotometricInterpretation("MONOCHROME2"),
	}
	src := codecHelpers.NewTestPixelData(frameInfo)
	// Data would contain actual JPEG 2000 codestream
	// src.AddFrame(j2kCompressedData)
	_ = src // Placeholder for example

	fmt.Printf("Example source metadata:\n")
	fmt.Printf("  Dimensions: %dx%d\n", frameInfo.Width, frameInfo.Height)
	fmt.Printf("  Bit depth: %d bits (allocated: %d)\n", frameInfo.BitDepth.BitsStored, frameInfo.BitDepth.BitsAllocated)
	fmt.Printf("  Components: %d\n", frameInfo.SamplesPerPixel)
	fmt.Printf("  Photometric: %s\n", frameInfo.PhotometricInterpretation.Value)
	fmt.Println()

	fmt.Println("To decode:")
	fmt.Println("  dst := codecHelpers.NewTestPixelData(frameInfo)")
	fmt.Println("  err := j2kCodec.Decode(context.Background(), src, dst, nil)")
	fmt.Println("  if err == nil {")
	fmt.Println("    data, _ := dst.Frame(context.Background(), 0)")
	fmt.Println("    // data contains uncompressed pixel data")
	fmt.Println("  }")
}

func codecInfoExample() {
	registry := codec.GlobalRegistry()
	j2kCodec, exists := registry.Lookup(transfer.JPEG2000Lossless)
	if !exists {
		fmt.Println("Codec not found")
		return
	}

	fmt.Printf("Codec Name: %s\n", j2kCodec.Name())

	ts := j2kCodec.TransferSyntax()
	fmt.Printf("Transfer Syntax:\n")
	fmt.Printf("  UID: %s\n", ts.UID().UID())

	fmt.Println()
	fmt.Println("Capabilities:")
	fmt.Println("  ✅ Decode: supported (JPEG 2000 Part 1 codestreams, .90/.92)")
	fmt.Println("  ✅ Encode: supported (5/3 reversible wavelet, lossless)")
	fmt.Println()
	fmt.Println("Supported features:")
	fmt.Println("  • Grayscale and RGB images")
	fmt.Println("  • 8-bit and 16-bit pixel data")
	fmt.Println("  • 5/3 reversible wavelet transform")
	fmt.Println("  • EBCOT Tier-1 and Tier-2 coding (MQ arithmetic coding)")
	fmt.Println("  • Multi-tile codestreams and multi-layer progression")
	fmt.Println("  • Decoding of 9/7 irreversible (lossy) codestreams")
	fmt.Println()
	fmt.Println("Related transfer syntaxes:")
	fmt.Println("  • .91 lossy: use the jpeg2000/lossy codec")
	fmt.Println("  • .201-.203: use the jpeg2000/htj2k codecs")
}
