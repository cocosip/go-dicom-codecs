package jpeg_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"

	"github.com/cocosip/go-dicom-codecs/jpeg/baseline"
	"github.com/cocosip/go-dicom-codecs/jpeg/extended"
	"github.com/cocosip/go-dicom-codecs/jpeg/lossless"
	"github.com/cocosip/go-dicom-codecs/jpeg/lossless14sv1"
)

const updateJPEGBaselineEnv = "UPDATE_JPEG_BASELINE"

// TestJPEGEncodedBytesFrozen pins the encoded output of every JPEG transfer
// syntax this module supports. The restructure that follows moves shared code
// between packages; these hashes are the proof that the bytes did not change.
//
// Fixtures are committed under testdata/baseline. Regenerate with:
//
//	UPDATE_JPEG_BASELINE=1 go test ./jpeg/ -run TestJPEGEncodedBytesFrozen
func TestJPEGEncodedBytesFrozen(t *testing.T) {
	tests := []struct {
		name       string
		fixture    string
		wantSHA256 string
		encode     func(t *testing.T) []byte
	}{
		{
			name:       "baseline_rgb_u8",
			fixture:    "baseline-rgb-u8.jpg",
			wantSHA256: "ca85083ca238a220b93e2b28dd610e81c7b75b8ceb4da70109f6abafa6b277c1",
			encode:     encodeBaselineRGBU8,
		},
		{
			name:       "extended_mono_u12",
			fixture:    "extended-mono-u12.jpg",
			wantSHA256: "691c6bfabc7b48d069566a4018f75ffe743931f0e006d7c52a2411ae9f1c3f57",
			encode:     encodeExtendedMonoU12,
		},
		{
			name:       "lossless_rgb_u8",
			fixture:    "lossless-rgb-u8.jpg",
			wantSHA256: "b5af1cd5e02e5bbca8c3300d51aa2270342fc754790c04e94f3b759ad2496086",
			encode:     encodeLosslessRGBU8,
		},
		{
			name:       "lossless14sv1_mono_u16",
			fixture:    "lossless14sv1-mono-u16.jpg",
			wantSHA256: "f0241a8e84845a397559cd3fa8f3a8cd2c559f224a41aa2e6d998df8f051b24f",
			encode:     encodeLosslessSV1MonoU16,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			actual := tt.encode(t)
			assertFrozenJPEG(t, filepath.Join("testdata", "baseline", tt.fixture), actual, tt.wantSHA256)
		})
	}
}

// Every frozen fixture shares the same geometry; only components and the sample
// range vary, so the pattern helper takes just those.
const (
	frozenWidth  = 32
	frozenHeight = 24
)

// deterministicPixels fills an 8-bit buffer with a stable pattern that exercises
// gradients and edges without depending on any random source.
func deterministicPixels(components int, maxValue byte) []byte {
	const width, height = frozenWidth, frozenHeight
	pixels := make([]byte, width*height*components)
	for c := 0; c < components; c++ {
		for y := 0; y < height; y++ {
			for x := 0; x < width; x++ {
				v := (x*7 + y*13 + c*29 + x*y*3) % int(maxValue)
				pixels[(y*width+x)*components+c] = byte(v)
			}
		}
	}
	return pixels
}

func encodeBaselineRGBU8(t *testing.T) []byte {
	t.Helper()
	const width, height, components = 32, 24, 3
	pixels := deterministicPixels(components, 255)
	encoded, err := baseline.Encode(pixels, width, height, components, 90)
	if err != nil {
		t.Fatalf("baseline.Encode: %v", err)
	}
	return encoded
}

func encodeExtendedMonoU12(t *testing.T) []byte {
	t.Helper()
	const width, height, components = 32, 24, 1
	// 12-bit samples are stored as 16-bit little-endian values.
	samples := deterministicPixels(components, 200)
	pixels := make([]byte, len(samples)*2)
	for i, v := range samples {
		pixels[2*i] = v
		pixels[2*i+1] = 0
	}
	encoded, err := extended.Encode(pixels, width, height, components, 12, 90)
	if err != nil {
		t.Fatalf("extended.Encode: %v", err)
	}
	return encoded
}

func encodeLosslessRGBU8(t *testing.T) []byte {
	t.Helper()
	const width, height, components = 32, 24, 3
	pixels := deterministicPixels(components, 255)
	encoded, err := lossless.Encode(pixels, width, height, components, 8, 1)
	if err != nil {
		t.Fatalf("lossless.Encode: %v", err)
	}
	return encoded
}

func encodeLosslessSV1MonoU16(t *testing.T) []byte {
	t.Helper()
	const width, height, components = 32, 24, 1
	samples := deterministicPixels(components, 200)
	pixels := make([]byte, len(samples)*2)
	for i, v := range samples {
		pixels[2*i] = v
		pixels[2*i+1] = 0
	}
	encoded, err := lossless14sv1.Encode(pixels, width, height, components, 16)
	if err != nil {
		t.Fatalf("lossless14sv1.Encode: %v", err)
	}
	return encoded
}

func assertFrozenJPEG(t *testing.T, path string, actual []byte, wantSHA256 string) {
	t.Helper()
	if os.Getenv(updateJPEGBaselineEnv) == "1" {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("create baseline directory: %v", err)
		}
		if err := os.WriteFile(path, actual, 0o644); err != nil {
			t.Fatalf("write baseline fixture: %v", err)
		}
		t.Logf("%s sha256 = %s", path, sha256Hex(actual))
	}
	expected, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read committed baseline %s: %v", path, err)
	}
	if !bytes.Equal(actual, expected) {
		t.Fatalf("JPEG output differs from committed baseline %s: got %d bytes, want %d",
			path, len(actual), len(expected))
	}
	gotSHA256 := sha256Hex(actual)
	if gotSHA256 != wantSHA256 {
		t.Fatalf("SHA256 for %s = %s, want literal %s", path, gotSHA256, wantSHA256)
	}
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
