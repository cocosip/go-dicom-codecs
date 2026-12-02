package jpegls_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"

	"github.com/cocosip/go-dicom-codecs/jpegls/lossless"
	"github.com/cocosip/go-dicom-codecs/jpegls/nearlossless"
)

const updateJPEGLSBaselineEnv = "UPDATE_JPEGLS_BASELINE"

// TestJPEGLSEncodedBytesFrozen pins encoded output for both JPEG-LS transfer
// syntaxes. jpegls currently duplicates ~37% of its encoder and decoder between
// the lossless and near-lossless packages; these hashes prove that merging them
// does not change a single byte.
//
// Regenerate with:
//
//	UPDATE_JPEGLS_BASELINE=1 go test ./jpegls/ -run TestJPEGLSEncodedBytesFrozen
func TestJPEGLSEncodedBytesFrozen(t *testing.T) {
	tests := []struct {
		name       string
		fixture    string
		wantSHA256 string
		encode     func(t *testing.T) []byte
	}{
		{
			name:       "lossless_mono_u8",
			fixture:    "lossless-mono-u8.jls",
			wantSHA256: "6b524837933ea6be09b5ff9298e4f9fd59c634e488a5ce74d44d543b0e0adaef",
			encode:     encodeLSMonoU8,
		},
		{
			name:       "lossless_rgb_u8",
			fixture:    "lossless-rgb-u8.jls",
			wantSHA256: "692fe20fe60a05454d7632e45c4fb15f4d984fc76c207c225fcd59f39976f152",
			encode:     encodeLSRGBU8,
		},
		{
			name:       "nearlossless_mono_u8_near2",
			fixture:    "nearlossless-mono-u8-near2.jls",
			wantSHA256: "bf3f5fc6c37e2057e6fa6518aec32dbb50d08a0d3cd2774016f8382561c2887f",
			encode:     encodeLSNearMonoU8,
		},
		{
			name:       "nearlossless_rgb_u8_near3",
			fixture:    "nearlossless-rgb-u8-near3.jls",
			wantSHA256: "317d406c486f80b7cfa53c2cbb7dcc067aa6f2c11b5f3a4d5276318f177a23e8",
			encode:     encodeLSNearRGBU8,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			actual := tt.encode(t)
			assertFrozenJPEGLS(t, filepath.Join("testdata", "baseline", tt.fixture), actual, tt.wantSHA256)
		})
	}
}

// Every frozen fixture shares the same geometry; only components and the
// sample range vary, so the pattern helper takes just those.
const (
	frozenLSWidth  = 32
	frozenLSHeight = 24
)

func deterministicLSPixels(components int) []byte {
	const width, height = frozenLSWidth, frozenLSHeight
	const maxValue = 255
	pixels := make([]byte, width*height*components)
	for c := 0; c < components; c++ {
		for y := 0; y < height; y++ {
			for x := 0; x < width; x++ {
				v := (x*7 + y*13 + c*29 + x*y*3) % maxValue
				pixels[(y*width+x)*components+c] = byte(v)
			}
		}
	}
	return pixels
}

func encodeLSMonoU8(t *testing.T) []byte {
	t.Helper()
	const width, height, components = 32, 24, 1
	pixels := deterministicLSPixels(components)
	encoded, err := lossless.Encode(pixels, width, height, components, 8)
	if err != nil {
		t.Fatalf("lossless.Encode: %v", err)
	}
	return encoded
}

func encodeLSRGBU8(t *testing.T) []byte {
	t.Helper()
	const width, height, components = 32, 24, 3
	pixels := deterministicLSPixels(components)
	encoded, err := lossless.Encode(pixels, width, height, components, 8)
	if err != nil {
		t.Fatalf("lossless.Encode: %v", err)
	}
	return encoded
}

func encodeLSNearMonoU8(t *testing.T) []byte {
	t.Helper()
	const width, height, components = 32, 24, 1
	pixels := deterministicLSPixels(components)
	encoded, err := nearlossless.Encode(pixels, width, height, components, 8, 2)
	if err != nil {
		t.Fatalf("nearlossless.Encode: %v", err)
	}
	return encoded
}

func encodeLSNearRGBU8(t *testing.T) []byte {
	t.Helper()
	const width, height, components = 32, 24, 3
	pixels := deterministicLSPixels(components)
	encoded, err := nearlossless.Encode(pixels, width, height, components, 8, 3)
	if err != nil {
		t.Fatalf("nearlossless.Encode: %v", err)
	}
	return encoded
}

func assertFrozenJPEGLS(t *testing.T, path string, actual []byte, wantSHA256 string) {
	t.Helper()
	if os.Getenv(updateJPEGLSBaselineEnv) == "1" {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("create baseline directory: %v", err)
		}
		if err := os.WriteFile(path, actual, 0o644); err != nil {
			t.Fatalf("write baseline fixture: %v", err)
		}
		t.Logf("%s sha256 = %s", path, jpeglsSHA256(actual))
	}
	expected, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read committed baseline %s: %v", path, err)
	}
	if !bytes.Equal(actual, expected) {
		t.Fatalf("JPEG-LS output differs from committed baseline %s: got %d bytes, want %d",
			path, len(actual), len(expected))
	}
	gotSHA256 := jpeglsSHA256(actual)
	if gotSHA256 != wantSHA256 {
		t.Fatalf("SHA256 for %s = %s, want literal %s", path, gotSHA256, wantSHA256)
	}
}

func jpeglsSHA256(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
