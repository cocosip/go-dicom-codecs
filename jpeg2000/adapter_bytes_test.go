package jpeg2000_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	dicomcodec "github.com/cocosip/go-dicom/pkg/dicom/codec"
	"github.com/cocosip/go-dicom/pkg/dicom/pixel"

	kit "github.com/cocosip/go-dicom-codecs/codec"
	"github.com/cocosip/go-dicom-codecs/jpeg2000/htj2k"
	"github.com/cocosip/go-dicom-codecs/jpeg2000/lossless"
	"github.com/cocosip/go-dicom-codecs/jpeg2000/lossy"
)

// adapterWidth and adapterHeight are large enough for the compression profiles
// to shrink their output. The adapters refuse to emit a codestream that is not
// smaller than the source, so a tiny fixture cannot exercise the lossy paths.
const (
	adapterWidth  = 128
	adapterHeight = 128
)

// frozenComment is the COM text recorded in the adapter baselines below. The
// encoder's default is derived from the module version, so it is pinned here;
// otherwise the frozen bytes change with any -X buildVersion injection.
const frozenComment = "go-dicom-codecs devel"

// TestJPEG2000AdapterBytesFrozen pins the bytes each public codec profile
// produces for one fixed input.
//
// These hashes are the restructure's safety net. They are produced through the
// same Encode/Decode calls a DICOM caller makes, so any change in parameter
// translation, quantisation, or codestream assembly shows up as a mismatch
// instead of as a silently different file.
func TestJPEG2000AdapterBytesFrozen(t *testing.T) {
	tests := []struct {
		name    string
		fixture string
		codec   dicomcodec.Codec
		params  dicomcodec.Parameters
		samples int
		bits    uint16
		want    string
	}{
		{
			name:    "lossless_mono_u16",
			fixture: "adapter-lossless-mono-u16.j2c",
			codec:   lossless.NewCodec(),
			params:  lossless.NewLosslessParameters().WithComment(frozenComment),
			samples: 1,
			bits:    16,
			want:    "8cc14f37f744e148e2e5a9e982c6f1ea904fa143e31ae79962a0fe608ff646aa",
		},
		{
			name:    "lossy_rgb_u8",
			fixture: "adapter-lossy-rgb-u8.j2c",
			codec:   lossy.NewCodec(),
			params:  lossy.NewLossyParameters().WithComment(frozenComment),
			samples: 3,
			bits:    8,
			want:    "620bb53c1c8df9abd8240df6a8b19fd53869b4c4facfd3819df9a6ead5a9ac48",
		},
		{
			name:    "htj2k_lossless_mono_u16",
			fixture: "adapter-htj2k-lossless-mono-u16.j2c",
			codec:   htj2k.NewLosslessCodec(),
			params:  htj2k.NewHTJ2KLosslessParameters().WithComment(frozenComment),
			samples: 1,
			bits:    16,
			want:    "8158c8b30e438df7ad238797576aeb6a8c69cc9dacbb330a2166026e0373f362",
		},
		{
			name:    "htj2k_rpcl_mono_u16",
			fixture: "adapter-htj2k-rpcl-mono-u16.j2c",
			codec:   htj2k.NewLosslessRPCLCodec(),
			params:  htj2k.NewHTJ2KLosslessParameters().WithComment(frozenComment),
			samples: 1,
			bits:    16,
			want:    "8158c8b30e438df7ad238797576aeb6a8c69cc9dacbb330a2166026e0373f362",
		},
		{
			name:    "htj2k_lossy_rgb_u8",
			fixture: "adapter-htj2k-lossy-rgb-u8.j2c",
			codec:   htj2k.NewCodec(80),
			params:  htj2k.NewHTJ2KParameters().WithComment(frozenComment),
			samples: 3,
			bits:    8,
			want:    "9835fbf58eb850c487be3d9e68a6b3491f7c8fe3bb3abc9147814a0e61b79628",
		},
	}

	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			encoded := encodeThroughAdapter(t, tt.codec, tt.params, tt.samples, tt.bits)
			path := filepath.Join("internal", "codestreamgen", "testdata", "baseline", tt.fixture)
			assertFrozenStream(t, path, encoded, tt.want)
		})
	}
}

// TestJPEG2000AdapterRoundTripIsExact requires the lossless profiles to give
// back exactly the pixels they were handed.
func TestJPEG2000AdapterRoundTripIsExact(t *testing.T) {
	tests := []struct {
		name    string
		codec   dicomcodec.Codec
		params  dicomcodec.Parameters
		samples int
		bits    uint16
	}{
		{
			name:    "lossless_mono_u16",
			codec:   lossless.NewCodec(),
			params:  lossless.NewLosslessParameters(),
			samples: 1,
			bits:    16,
		},
		{
			name:    "htj2k_lossless_mono_u16",
			codec:   htj2k.NewLosslessCodec(),
			params:  htj2k.NewHTJ2KLosslessParameters(),
			samples: 1,
			bits:    16,
		},
		{
			name:    "htj2k_rpcl_mono_u16",
			codec:   htj2k.NewLosslessRPCLCodec(),
			params:  htj2k.NewHTJ2KLosslessParameters(),
			samples: 1,
			bits:    16,
		},
	}

	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			original := adapterPixels(tt.samples, tt.bits)
			encoded := encodeThroughAdapter(t, tt.codec, tt.params, tt.samples, tt.bits)
			decoded := decodeThroughAdapter(t, tt.codec, encoded, tt.samples, tt.bits)
			if !bytes.Equal(original, decoded) {
				t.Fatalf("lossless round trip changed pixels: %d bytes in, %d out",
					len(original), len(decoded))
			}
		})
	}
}

func frameInfo(samples int, bits uint16) dicomcodec.FrameInfo {
	photo := "MONOCHROME2"
	if samples > 1 {
		photo = "RGB"
	}
	return kit.NewFrameInfo(adapterWidth, adapterHeight, bits, bits, bits-1, uint16(samples),
		false, pixel.PlanarConfiguration(0), pixel.MustParsePhotometricInterpretation(photo))
}

func encodeThroughAdapter(t *testing.T, c dicomcodec.Codec, params dicomcodec.Parameters,
	samples int, bits uint16) []byte {
	t.Helper()
	info := frameInfo(samples, bits)
	in := &testFrame{info: info, data: adapterPixels(samples, bits)}
	out := &testFrame{info: info, compressed: true}
	if err := c.Encode(context.Background(), in, out, params); err != nil {
		t.Fatalf("encode: %v", err)
	}
	return out.data
}

func decodeThroughAdapter(t *testing.T, c dicomcodec.Codec, encoded []byte,
	samples int, bits uint16) []byte {
	t.Helper()
	info := frameInfo(samples, bits)
	in := &testFrame{info: info, data: encoded, compressed: true}
	out := &testFrame{info: info}
	if err := c.Decode(context.Background(), in, out, nil); err != nil {
		t.Fatalf("decode: %v", err)
	}
	return out.data
}

// testFrame is the minimal single-frame FrameSource and FrameSink a codec needs
// to run without a DICOM dataset.
type testFrame struct {
	info       dicomcodec.FrameInfo
	data       []byte
	compressed bool
}

func (f *testFrame) FrameInfo() dicomcodec.FrameInfo { return f.info }
func (f *testFrame) Encapsulated() bool              { return f.compressed }

func (f *testFrame) FrameCount() int {
	if f.data == nil {
		return 0
	}
	return 1
}

func (f *testFrame) Frame(ctx context.Context, index int) ([]byte, error) {
	if index != 0 || f.data == nil {
		return nil, fmt.Errorf("missing frame %d", index)
	}
	return f.data, ctx.Err()
}

func (f *testFrame) SetFrameInfo(info dicomcodec.FrameInfo) error {
	if err := info.Validate(); err != nil {
		return err
	}
	f.info = info
	return nil
}

func (f *testFrame) AddFrame(ctx context.Context, data []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if f.data != nil || len(data) == 0 {
		return fmt.Errorf("expected exactly one nonempty output frame")
	}
	f.data = data
	return nil
}

// adapterPixels builds a smooth low-frequency ramp. The lossy profiles reject
// output that is not smaller than the source, so high-frequency noise would
// make their tests fail for reasons unrelated to correctness.
func adapterPixels(samples int, bits uint16) []byte {
	bytesPer := int(bits) / 8
	buf := make([]byte, adapterWidth*adapterHeight*samples*bytesPer)
	pos := 0
	for y := 0; y < adapterHeight; y++ {
		for x := 0; x < adapterWidth; x++ {
			for c := 0; c < samples; c++ {
				v := x*2 + y*3 + c*40 + (x/8+y/8+c)*5
				if bits == 8 {
					buf[pos] = byte(v & 0xFF)
					pos++
					continue
				}
				u := uint16(v & 0xFFFF)
				buf[pos] = byte(u >> 8)
				buf[pos+1] = byte(u)
				pos += 2
			}
		}
	}
	return buf
}

// assertFrozenStream compares the encoded bytes against the committed fixture
// and against the pinned digest.
func assertFrozenStream(t *testing.T, path string, actual []byte, wantSHA256 string) {
	t.Helper()

	written, err := os.ReadFile(filepath.FromSlash(path))
	if err != nil {
		t.Fatalf("read committed baseline %s: %v", path, err)
	}
	if !bytes.Equal(actual, written) {
		t.Fatalf("codestream differs from committed baseline %s: got %d bytes, want %d",
			path, len(actual), len(written))
	}

	live := sha256.Sum256(actual)
	if wantSHA256 != "" && hex.EncodeToString(live[:]) != wantSHA256 {
		t.Fatalf("codestream sha256 = %s, want %s", hex.EncodeToString(live[:]), wantSHA256)
	}
}
