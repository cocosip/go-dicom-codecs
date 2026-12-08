package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/csv"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	kit "github.com/cocosip/go-dicom-codecs/codec"
	"github.com/cocosip/go-dicom-codecs/jpeg2000/htj2k"
	"github.com/cocosip/go-dicom/pkg/dicom/pixel"
)

func TestNativeReferenceFrameProtocol(t *testing.T) {
	var requests bytes.Buffer
	reply := binary.LittleEndian.AppendUint32(nil, 2)
	reply = binary.LittleEndian.AppendUint64(reply, math.Float64bits(0.125))
	reply = append(reply, 10, 20)
	client := referenceClient{request: &requests, reply: bytes.NewReader(reply)}
	info := kit.NewFrameInfo(2, 1, 8, 8, 7, 1, false, pixel.InterleavedPlanar, pixel.Monochrome2)
	out, medianNS, err := client.measure("1.2.840.10008.1.2.4.80", frame{info: info, data: []byte{3, 4}}, true, 5)
	if err != nil || medianNS != 125000 || !out.compressed || !bytes.Equal(out.data, []byte{10, 20}) {
		t.Fatalf("unexpected response: %+v, %d ns, %v", out, medianNS, err)
	}
	var want []byte
	for _, word := range []uint32{80, 1, 5, 2, 1, 8, 1, 1, 0, 0, 2} {
		want = binary.LittleEndian.AppendUint32(want, word)
	}
	want = append(want, 3, 4)
	if !bytes.Equal(requests.Bytes(), want) {
		t.Fatalf("request bytes = %x, want %x", requests.Bytes(), want)
	}
}

const (
	flagCodec = "-codec"
	flagCase  = "-case"
)

func TestEmbeddedBenchmarkFixture(t *testing.T) {
	var output bytes.Buffer
	err := run(context.Background(), []string{flagCodec, familyRLE, flagCase, fixtureMono8Flat, "-runs", "1"}, &output)
	if err != nil || !strings.Contains(output.String(), "mono8-flat,0,rle") {
		t.Fatalf("embedded fixture run: %v\n%s", err, &output)
	}
}

// TestRoundsRepeatSamples checks that every round contributes its samples, so a
// median over rounds is not just the first round repeated.
func TestRoundsRepeatSamples(t *testing.T) {
	var output bytes.Buffer
	err := run(context.Background(), []string{flagCodec, familyRLE, flagCase, fixtureMono8Flat, "-runs", "2", "-rounds", "3"}, &output)
	if err != nil {
		t.Fatalf("rounds run: %v\n%s", err, &output)
	}
	records, err := csv.NewReader(strings.NewReader(output.String())).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 2 {
		t.Fatalf("expected header and one row, got %d records", len(records))
	}
	header, row := records[0], records[1]
	samples := 0
	for i, name := range header {
		if name == "go_samples_ns" {
			samples = len(strings.Fields(row[i]))
		}
	}
	if samples != 6 {
		t.Fatalf("expected 6 samples (2 runs x 3 rounds), got %d", samples)
	}
}

func TestRejectInvalidRoundCount(t *testing.T) {
	var output bytes.Buffer
	err := run(context.Background(), []string{flagCodec, familyRLE, "-rounds", "0"}, &output)
	if err == nil || !strings.Contains(err.Error(), "rounds") {
		t.Fatalf("expected a rounds range error, got %v", err)
	}
}

func TestCropRetainsTheRequestedPixels(t *testing.T) {
	info := kit.NewFrameInfo(4, 3, 8, 8, 7, 1, false, pixel.InterleavedPlanar, pixel.Monochrome2)
	source := frame{info: info, data: []byte{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11}}
	result, err := cropFrame(source, [4]uint16{1, 1, 2, 2})
	if err != nil || result.info.Width != 2 || result.info.Height != 2 ||
		!bytes.Equal(result.data, []byte{5, 6, 9, 10}) {
		t.Fatalf("unexpected crop: %+v, %v", result, err)
	}
}

func TestRejectEmptySelectionBeforeOpeningFixtures(t *testing.T) {
	var output bytes.Buffer
	err := run(context.Background(), []string{"-fixtures", t.TempDir(), flagCodec, "made-up"}, &output)
	if err == nil || !strings.Contains(err.Error(), "no matching cases") {
		t.Fatalf("expected no matching cases, got %v", err)
	}
	if output.Len() != 0 {
		t.Fatalf("unexpected output: %s", &output)
	}
}

func TestRepeatedDecodeKeepsFrozenInputIntact(t *testing.T) {
	ctx := context.Background()
	info := kit.NewFrameInfo(96, 80, 8, 8, 7, 1, false, pixel.InterleavedPlanar, pixel.Monochrome2)
	data := make([]byte, 96*80)
	for i := range data {
		data[i] = byte(i ^ (i >> 3))
	}
	j := job{profile: profile{codec: htj2k.NewLosslessCodec()}}
	encoded, _, err := j.measureGo(ctx, frame{info: info, data: data}, true, 0)
	if err != nil {
		t.Fatal(err)
	}
	original := bytes.Clone(encoded.data)
	decoded, _, err := j.measureGo(ctx, encoded, false, 1)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(original, encoded.data) || !bytes.Equal(data, decoded.data) {
		t.Fatal("repeated decode changed the input or reconstructed pixels")
	}
}

func TestPixelErrorUsesSignedStoredPrecision(t *testing.T) {
	layout := shape{Width: 2, Height: 1, Samples: 1, Allocated: 16, Stored: 12, High: 11, Signed: true}
	got, err := pixelError(layout, []byte{0xff, 0x0f, 0, 0}, []byte{0, 0, 3, 0})
	if err != nil || got.max != 3 || got.mse != 5 {
		t.Fatalf("expected max 3 and MSE 5, got %+v, %v", got, err)
	}
}

// TestStripMainHeaderComments checks that the encoder-identity COM segment is
// removed from the main header while tile data and the other segments survive.
func TestStripMainHeaderComments(t *testing.T) {
	segment := func(marker byte, payload []byte) []byte {
		length := len(payload) + 2
		return append([]byte{0xFF, marker, byte(length >> 8), byte(length)}, payload...)
	}
	soc := []byte{0xFF, 0x4F}
	siz := segment(0x51, []byte{0, 0, 0, 1})
	com := segment(0x64, []byte("encoder identity"))
	sot := segment(0x90, []byte{0, 0, 0, 0, 0, 1, 0, 1})
	pixels := []byte{0xFF, 0x93, 1, 2, 3}

	full := append(soc, siz...)
	full = append(full, com...)
	full = append(full, sot...)
	full = append(full, pixels...)
	want := append(append(append([]byte{}, soc...), siz...), sot...)
	want = append(want, pixels...)

	if got := stripMainHeaderComments(full); !bytes.Equal(got, want) {
		t.Fatalf("stripped stream = % X, want % X", got, want)
	}
	for _, input := range [][]byte{nil, {0x00}, {0xFF}, {0xFF, 0x51, 0, 9}} {
		if got := stripMainHeaderComments(input); !bytes.Equal(got, input) {
			t.Fatalf("malformed input % X was rewritten to % X", input, got)
		}
	}
}

// TestFramesCommandWritesFixturePayload checks that the dumped bytes are the
// payload the matrix encodes: the hash must equal the CSV input_sha256 value.
func TestFramesCommandWritesFixturePayload(t *testing.T) {
	const inputSHA256 = "1f5f1b1c1a57606a55d7e4212ee2655c8205b45e264bd55057f7388c258deef8"
	dir := t.TempDir()
	var output bytes.Buffer
	err := run(context.Background(), []string{"frames", flagCase, fixtureMono8Flat, "-frame", "0", "-out", dir}, &output)
	if err != nil {
		t.Fatalf("frames run: %v\n%s", err, &output)
	}
	if !strings.Contains(output.String(), inputSHA256) {
		t.Fatalf("frames output does not report %s:\n%s", inputSHA256, &output)
	}
	data, err := os.ReadFile(filepath.Join(dir, fixtureMono8Flat+"-f0.bin"))
	if err != nil {
		t.Fatalf("read dumped frame: %v", err)
	}
	if got := digest(data); got != inputSHA256 {
		t.Fatalf("dumped frame hash = %s, want %s", got, inputSHA256)
	}
}

// TestReferenceCommentText checks the translation from a reference COM payload
// to the comment this module's encoder must be configured with.
func TestReferenceCommentText(t *testing.T) {
	if got, ok := referenceCommentText([]byte{0, 1, 'O', 'p', 'e', 'n'}); !ok || got != "Open" {
		t.Fatalf("payload = %q, %t", got, ok)
	}
	if _, ok := referenceCommentText([]byte("no registration")); ok {
		t.Fatal("payload without the two-byte registration was accepted")
	}
	if _, ok := referenceCommentText(nil); ok {
		t.Fatal("empty payload was accepted")
	}
}

// TestMainHeaderCommentPayload checks the COM payload extraction against a
// synthetic main header and requires a missing COM to be reported.
func TestMainHeaderCommentPayload(t *testing.T) {
	segment := func(marker byte, payload []byte) []byte {
		length := len(payload) + 2
		return append([]byte{0xFF, marker, byte(length >> 8), byte(length)}, payload...)
	}
	header := []byte{0xFF, 0x4F}
	header = append(header, segment(0x51, []byte{0, 0, 0, 1})...)
	header = append(header, segment(0x64, []byte{0, 1, 'O', 'p', 'e', 'n'})...)
	header = append(header, segment(0x90, []byte{0, 0, 0, 0, 0, 1, 0, 1})...)

	payload, ok := mainHeaderCommentPayload(header)
	if !ok || !bytes.Equal(payload, []byte{0, 1, 'O', 'p', 'e', 'n'}) {
		t.Fatalf("payload = % X, %t", payload, ok)
	}
	noComment := header[:4]
	if _, ok := mainHeaderCommentPayload(noComment); ok {
		t.Fatal("main header without COM reported a payload")
	}
}
