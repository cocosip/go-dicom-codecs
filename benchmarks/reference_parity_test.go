package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"

	"github.com/cocosip/go-dicom-codecs/jpeg2000/lossless"
)

// TestInteropLosslessCodestreamMatchesReference compares the JPEG 2000 lossless
// codestream this module writes with the one the native OpenJPEG reference
// writes for the same pixels.
//
// The comparison is byte for byte. The only stream metadata allowed to differ
// is the encoder-identity COM (0xFF64) comment: the reference names itself and
// its OpenJPEG version, while this encoder writes its own module version. The
// test therefore checks both directions:
//
//   - with the reference's comment text supplied as our own, the complete
//     codestreams are identical, so tile data, pass allocation, packet headers,
//     Psot accounting and the MQ flush can never drift;
//   - with the default comment, deleting only the COM segments still leaves
//     identical codestreams, so the COM segment is proved to be the sole
//     difference.
//
// The reference binary is not vendored. Point DICOM_NATIVE_BENCH at it, or
// leave the default location used by the benchmark harness in place; without
// the binary the test skips rather than silently passing on a weaker check.
func TestInteropLosslessCodestreamMatchesReference(t *testing.T) {
	native := nativeReferenceExecutable()
	if native == "" {
		t.Skip("native reference not found; set DICOM_NATIVE_BENCH to run this test")
	}
	ctx := context.Background()
	ref, err := startReference(ctx, native)
	if err != nil {
		t.Fatalf("start native reference: %v", err)
	}
	defer ref.abort()
	defer func() {
		if err := ref.finish(); err != nil && !t.Failed() {
			t.Errorf("native reference exited with: %v", err)
		}
	}()

	for _, name := range []string{fixtureMono12Detail, "mono14", fixtureRGB8Odd} {
		name := name
		t.Run(name, func(t *testing.T) {
			p := profileByName(t, profileJ2KLossless)
			source := loadFrame(ctx, t, name)
			ourDefault := encodeFixture(ctx, t, p, name)
			reference, _, err := ref.measure(p.codec.TransferSyntax().UID().UID(), source, true, 0)
			if err != nil {
				t.Fatalf("native reference encode: %v", err)
			}

			ourNoCOM := stripMainHeaderCOM(t, ourDefault.data)
			referenceNoCOM := stripMainHeaderCOM(t, reference.data)
			if !bytes.Equal(ourNoCOM, referenceNoCOM) {
				off, our, want := firstByteDifference(ourNoCOM, referenceNoCOM)
				t.Fatalf("codestreams differ at byte %d beyond the COM marker: ours %x, reference %x", off, our, want)
			}
			assertOnlyCOMdiffers(t, ourDefault.data, reference.data)

			comment := mainHeaderCOMText(t, reference.data)
			if comment == "" {
				t.Skip("reference stream has no COM marker to align")
			}
			matched := encodeLosslessWithComment(ctx, t, p, source, comment)
			if !bytes.Equal(matched.data, reference.data) {
				off, our, want := firstByteDifference(matched.data, reference.data)
				t.Fatalf("codestream with matching COM comment differs at byte %d: ours %x, reference %x", off, our, want)
			}
		})
	}
}

// assertOnlyCOMdiffers requires the two codestreams to be identical outside a
// single COM segment in the main header, at the same offset in both.
func assertOnlyCOMdiffers(t *testing.T, ours, reference []byte) {
	t.Helper()
	ourSegments := mainHeaderCOM(t, ours)
	refSegments := mainHeaderCOM(t, reference)
	if len(ourSegments) != 1 || len(refSegments) != 1 {
		t.Fatalf("expected exactly one COM segment, got %d in ours and %d in reference", len(ourSegments), len(refSegments))
	}
	ourSeg, refSeg := ourSegments[0], refSegments[0]
	if ourSeg[0] != refSeg[0] {
		t.Fatalf("COM offset differs: ours %d, reference %d", ourSeg[0], refSeg[0])
	}
	if !bytes.Equal(ours[:ourSeg[0]], reference[:refSeg[0]]) {
		t.Fatalf("codestreams differ before the COM segment")
	}
	if !bytes.Equal(ours[ourSeg[1]:], reference[refSeg[1]:]) {
		t.Fatalf("codestreams differ after the COM segment")
	}
}

// nativeReferenceExecutable returns the C/C++ reference binary the benchmark
// harness uses, or an empty string when this checkout does not have one.
func nativeReferenceExecutable() string {
	if path := os.Getenv("DICOM_NATIVE_BENCH"); path != "" {
		return path
	}
	path := filepath.Join("..", ".cache", "benchmarks", "native", "dicom-native-bench.exe")
	if _, err := os.Stat(path); err == nil {
		return path
	}
	return ""
}

// encodeLosslessWithComment encodes one frame with an explicit COM text, so the
// comparison can isolate the comment from every other byte the encoder writes.
func encodeLosslessWithComment(ctx context.Context, t *testing.T, p profile, source frame, comment string) frame {
	t.Helper()
	params := lossless.NewLosslessParameters().WithComment(comment)
	input := source.owned()
	output := frame{info: source.info, compressed: true}
	if err := p.codec.Encode(ctx, &input, &output, params); err != nil {
		t.Fatalf("encode with comment: %v", err)
	}
	if len(output.data) == 0 {
		t.Fatal("encoder returned an empty frame")
	}
	return output
}

// isLengthMarker reports whether a JPEG 2000 marker carries a 16-bit length.
func isLengthMarker(marker byte) bool {
	switch marker {
	case 0x50, 0x51, 0x52, 0x53, 0x55, 0x57, 0x58,
		0x5C, 0x5D, 0x5E, 0x5F, 0x61, 0x63, 0x64,
		0x74, 0x75, 0x77, 0x78, 0x90, 0x91, 0x92:
		return true
	}
	return false
}

// mainHeaderCOM returns the byte ranges of COM segments in the main header.
// It stops at SOT, before compressed tile data can contain marker-like bytes.
func mainHeaderCOM(t *testing.T, data []byte) [][2]int {
	t.Helper()
	var segments [][2]int
	for i := 0; i+4 <= len(data); {
		if data[i] != 0xFF {
			i++
			continue
		}
		marker := data[i+1]
		if marker == 0x90 {
			break
		}
		if marker == 0x64 {
			length := int(binary.BigEndian.Uint16(data[i+2 : i+4]))
			if length < 2 || i+2+length > len(data) {
				t.Fatalf("malformed COM at %d: length %d", i, length)
			}
			segments = append(segments, [2]int{i, i + 2 + length})
			i += 2 + length
			continue
		}
		if !isLengthMarker(marker) {
			i += 2
			continue
		}
		length := int(binary.BigEndian.Uint16(data[i+2 : i+4]))
		if length < 2 || i+2+length > len(data) {
			t.Fatalf("malformed marker %02X at %d: length %d", marker, i, length)
		}
		i += 2 + length
	}
	return segments
}

// mainHeaderCOMText returns the first COM text in the main header.
func mainHeaderCOMText(t *testing.T, data []byte) string {
	t.Helper()
	segments := mainHeaderCOM(t, data)
	if len(segments) == 0 {
		return ""
	}
	seg := segments[0]
	return string(data[seg[0]+6 : seg[1]])
}

// stripMainHeaderCOM removes every COM segment from the main header.
func stripMainHeaderCOM(t *testing.T, data []byte) []byte {
	t.Helper()
	segments := mainHeaderCOM(t, data)
	out := make([]byte, 0, len(data))
	previous := 0
	for _, seg := range segments {
		out = append(out, data[previous:seg[0]]...)
		previous = seg[1]
	}
	out = append(out, data[previous:]...)
	return out
}

// firstByteDifference reports the first offset where the streams disagree and
// a short window around it from each, for a readable test failure.
func firstByteDifference(a, b []byte) (int, []byte, []byte) {
	n := min(len(a), len(b))
	for i := 0; i < n; i++ {
		if a[i] != b[i] {
			lo, hi := max(0, i-4), min(n, i+8)
			return i, a[lo:hi], b[lo:hi]
		}
	}
	if len(a) != len(b) {
		return n, a[n:], b[n:]
	}
	return n, nil, nil
}
