package lossless

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"testing"
)

// TestDecodeLineInterleaved checks an ILV 1 stream produced by the fo-dicom
// reference codec. The stream declares RGB with Planar Configuration 0 but
// interleaves component lines, which DICOM PS3.5 8.2 allows.
func TestDecodeLineInterleaved(t *testing.T) {
	data, err := os.ReadFile("../testdata/lossless/line-interleaved.jls")
	if err != nil {
		t.Fatal(err)
	}

	pixels, width, height, components, bitDepth, err := Decode(data)
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	if width != 960 || height != 540 || components != 3 || bitDepth != 8 {
		t.Fatalf("layout = %dx%d with %d components at %d bits, want 960x540x3 at 8 bits",
			width, height, components, bitDepth)
	}

	sum := sha256.Sum256(pixels)
	const want = "a86b7f82e5f60a65e5ba234c5cb7265bc8d5047186b00e22672e43c3c687acab"
	if got := hex.EncodeToString(sum[:]); got != want {
		t.Fatalf("decoded SHA-256 = %s, want %s", got, want)
	}
}
