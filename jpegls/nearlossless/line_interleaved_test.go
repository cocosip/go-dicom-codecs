package nearlossless

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"testing"
)

// TestDecodeLineInterleaved checks an ILV 1 near-lossless stream produced by
// the fo-dicom reference codec.
func TestDecodeLineInterleaved(t *testing.T) {
	data, err := os.ReadFile("../testdata/nearlossless/line-interleaved.jls")
	if err != nil {
		t.Fatal(err)
	}

	pixels, width, height, components, bitDepth, near, err := Decode(data)
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	if width != 960 || height != 540 || components != 3 || bitDepth != 8 {
		t.Fatalf("layout = %dx%d with %d components at %d bits, want 960x540x3 at 8 bits",
			width, height, components, bitDepth)
	}
	if near != 2 {
		t.Fatalf("NEAR = %d, want 2 (from the codestream)", near)
	}

	sum := sha256.Sum256(pixels)
	const want = "949a39791c539b1b8430679aef2f27568264dd29b5c749d935ca17e8aa848c03"
	if got := hex.EncodeToString(sum[:]); got != want {
		t.Fatalf("decoded SHA-256 = %s, want %s", got, want)
	}
}
