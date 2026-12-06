package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"testing"
)

// Interoperability and byte-identity regression tests.
//
// These exist to prove that the jpeg/jpegls restructure (moving the container
// layer to internal/jpegseg, merging both JPEG-LS implementations into
// internal/jpegls) changed neither what this module writes nor how it reads
// streams produced by the C/C++ reference.
//
// The cases below mirror the encode/decode fixture lists in profiles()
// exactly, so this file cannot drift out of sync with the benchmark matrix.

// frozenRecord pins one expected digest together with what it covers.
type frozenRecord struct {
	fixture string
	codec   string
	encode  bool
	sha256  string
}

// frozenDecode covers every reference-produced stream in the corpus. A match
// means we still interpret a foreign encoder's output byte-for-byte the same.
var frozenDecode = []frozenRecord{
	{"ref-rle", familyRLE, false, "aa35bb989dc17551754ad5d3163c8885b4c1239fc64b1d61bd2a023b3d74d6eb"},
	{"ref-jpeg422", profileJPEGBaseline, false, "c9537babf80067dc4cdff1c84e172e9de3ca87d9a1c2582bf8c50ea7915c5b4c"},
	{"ref-jpeg444", profileJPEGBaseline, false, "5e846eb63e2963c1abd6993f5e9c8b8e83112a19c51da635250385948e6dc7f1"},
	{"ref-jpeg-extended-12bit", profileJPEGExtended, false, "f2bd568f03f45fce495d2d1f537f21bcb60c1323a1e2ca0e047f655af3c1aaf1"},
	{"ref-jpeg-lossless-p14", profileJPEGLossless, false, "fc8130c168e9b3f389c19c0e6d91e17f30bb0f42faf5131b3c2960783dd75b36"},
	{"ref-jpeg70", profileJPEGSV1, false, "e7855e7dc4921c57f115bd38c8e887218089cd728f078d8652044239a6a99eb0"},
	{"ref-jls80", profileJPEGLSLossless, false, "a86b7f82e5f60a65e5ba234c5cb7265bc8d5047186b00e22672e43c3c687acab"},
	{"ref-jls81", profileJPEGLSNear, false, "949a39791c539b1b8430679aef2f27568264dd29b5c749d935ca17e8aa848c03"},
	// The colour fixture decoded from our own encoder's output, which is the
	// sample-interleaved form the reference encoder emits for colour data.
	{fixtureRGB8Odd, profileJPEGLSLossless, false, "fc8130c168e9b3f389c19c0e6d91e17f30bb0f42faf5131b3c2960783dd75b36"},
	{fixtureRGB8Odd, profileJPEGLSNear, false, "b9a07919a8cd1f1fe82f21ce4c6690422d7fa8c3b8b717951eae3cc5a3f1739d"},
	// These two are uncompressed inputs the jpegls profiles also decode, as a
	// passthrough check that runs alongside the reference streams.
	{fixtureMono12Detail, profileJPEGLSLossless, false, "49e5574921be896e1c08aba1f38d2dea3084f9ba45536c0248730ba1356690a8"},
	{fixtureMono12Detail, profileJPEGLSNear, false, "6f4524f2a3bc914effca6ab85e580846067ccbe40ea6f7ea3f0e5ff3e7d93677"},
	{"ref-j2k90", profileJ2KLossless, false, "1d80804ce3bf58f9b2b2171b071c9426469197ec0b772aaa17b7c44d42994224"},
	{"ref-j2k91", profileJ2KLossy, false, "ad39d8f2921ac3588857eb87f7b609a844d4bfd09e18b74eb2f872e2ec7333c8"},
	{"ref-htj2k-lossless", profileHTJ2KLossless, false, "d0a8050a7038980ddbde26faceec668e698ff8828734ec6873c200a36e6b9785"},
	{"ref-htj2k-lossless-rpcl", profileHTJ2KRPCL, false, "d0a8050a7038980ddbde26faceec668e698ff8828734ec6873c200a36e6b9785"},
	{"ref-htj2k-lossy", profileHTJ2KLossy, false, "347a869c0d051d458d9adc9ce53f76341dd585e73f0d37082c1fc67c97c4e8c6"},
}

// frozenEncode covers the codestream this module writes for each profile,
// using the same uncompressed fixtures the benchmark encodes.
var frozenEncode = []frozenRecord{
	{fixtureMono8Flat, familyRLE, true, "42dd84647480f57fa9d57bc21b9bc97f7acb54fc1857b3334c0681e35828f6dc"},
	{fixtureMono16Signed, familyRLE, true, "58e718f96a4adce815d42280767120f73256836f56366b3a5b32153a0d06b1c3"},
	{fixtureRGB8Odd, familyRLE, true, "c3d63d31700005939dcb86395d4afec5b5e5acd4a1084e18cec4325f6d116754"},
	{"palette8", familyRLE, true, "8012bef147d24188287ac348dfb8a3b8dfae09ca6909eb713f62853c57c588dc"},
	{fixtureMono8Flat, profileJPEGBaseline, true, "1cc86841787241d217101e2ee6c3ab960f7c1781921b5c689734a6f36f378df2"},
	{fixtureRGB8Odd, profileJPEGBaseline, true, "913cf92d203e34cac2060b97b9baf77229907e358deb4fd724ce7d066f4d0b62"},
	{fixtureMono12Detail, profileJPEGExtended, true, "67bc60d79a6975a2808dc8c659ab51c35eee41809f5d96c298e636ce6fabe970"},
	{fixtureMono12Smooth, profileJPEGExtended, true, "c5031db2e44daca04987110dab3fe00b7913a795da88c3357d20b2f621f22ba1"},
	{"mono16-unsigned", profileJPEGLossless, true, "8e7ec935fc3dd95ecc6b08bc8d78b9f154f0739ea1e309e0cb2d826a558525cf"},
	{fixtureRGB8Odd, profileJPEGLossless, true, "6fdc4980e09dfb62e3803c326957f39e126cb65d5e03dea97d24c7c6cb0403b6"},
	{fixtureMono16Signed, profileJPEGSV1, true, "db869af0c6fc16234652c6fad2ec20faf868693869638eb792d7f58e34c40afc"},
	{fixtureMono12Detail, profileJPEGLSLossless, true, "2e50531f0861c363a9808b3620e3cec50ebc8545657cf2ebb8d620efba76f603"},
	{fixtureMono16Signed, profileJPEGLSLossless, true, "41a2008e58797cf50f70f963286af8796d8e1eec41b7d2c6c1446d3a738cf011"},
	{fixtureRGB8Odd, profileJPEGLSLossless, true, "701b14bb782469df49a414cb5f035e6f539022b9a72a7afef6faa4d35dfba1ab"},
	{fixtureMono12Detail, profileJPEGLSNear, true, "16e2be0678daf74a0318bc447b970eaa09e3a05a6ef5f6915e397fa2ced237e8"},
	{"mono10-inverted", profileJPEGLSNear, true, "801c16921cff4230b77075cd9e017ebb276014b8334c0af86b9d575bc18f8dfa"},
	{fixtureRGB8Odd, profileJPEGLSNear, true, "48b8d8dd5c93684ccc515bef558d469b7eecd4bc12f66d9c574dc41cb0e7cead"},
	{fixtureMono12Detail, profileJ2KLossless, true, "dc823b12ea94e1609860b38518d371b8b0417b08cc099a2fe940d3d222c3aaff"},
	{"mono14", profileJ2KLossless, true, "8ff8ba233c8f0caad780acc3b36e06697e9993f54d4c96a7f9bb80b2d677a884"},
	{fixtureRGB8Odd, profileJ2KLossless, true, "64bc4babf07a951e6d55dca60e52b65044c3ae17aa4ad2fdc5ec72dbfb276ec9"},
	{fixtureMono12Detail, profileJ2KLossy, true, "c7c6b3ce32a3bf57c644afbc584fdea71924becd92e43ee250e562482aca2214"},
	{fixtureRGB8Odd, profileJ2KLossy, true, "afceb048be905fbb3589fc97ad38a4697524f4a949d15bb7e91450489dcf9da3"},
	{fixtureMono12Smooth, profileHTJ2KLossless, true, "2984f7b5219e25afe4c852595825bc1cf84e7c712c03748fc9a82c9a0964bd0d"},
	{fixtureMono16Signed, profileHTJ2KLossless, true, "e0a1b7846695a98f3a2f6cb9b48b083334535f2270f723d53d3c0b788ca5eb5e"},
	{fixtureMono12Smooth, profileHTJ2KRPCL, true, "2984f7b5219e25afe4c852595825bc1cf84e7c712c03748fc9a82c9a0964bd0d"},
	{fixtureMono12Smooth, profileHTJ2KLossy, true, "59d8fdf2e932f033943888f92d2fa093b9cfa126ccb3f0c7313e2734183b1e95"},
}

// losslessProfiles reconstruct exactly; a round trip must be bit-identical.
var losslessProfiles = map[string]bool{
	familyRLE: true, profileJPEGLossless: true, profileJPEGSV1: true,
	profileJPEGLSLossless: true, profileJ2KLossless: true, profileHTJ2KLossless: true,
	profileHTJ2KRPCL: true,
}

func profileByName(t *testing.T, name string) profile {
	t.Helper()
	for _, p := range profiles() {
		if p.name == name {
			return p
		}
	}
	t.Fatalf("no profile named %q", name)
	return profile{}
}

func digestHex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func loadFrame(ctx context.Context, t *testing.T, name string) frame {
	t.Helper()
	fx, err := loadFixture(ctx, "", name)
	if err != nil {
		t.Fatalf("%s: load fixture: %v", name, err)
	}
	if len(fx.frames) == 0 {
		t.Fatalf("%s: fixture has no frames", name)
	}
	return fx.frames[0].owned()
}

// decodeFixture decodes a fixture through the given profile. Reference streams
// are decoded directly; an uncompressed fixture is first encoded by the same
// profile, exactly as the benchmark's own decode job does, so the case stays a
// real decode rather than a no-op passthrough.
func decodeFixture(ctx context.Context, t *testing.T, p profile, name string) frame {
	t.Helper()
	j := job{profile: p, fixture: name, encode: false}
	src := loadFrame(ctx, t, name)
	if !src.compressed {
		var err error
		src, _, err = j.decodeInput(ctx, src, "", 0)
		if err != nil {
			t.Fatalf("%s/%s prepare stream: %v", name, p.name, err)
		}
	}
	out, _, err := j.measureGo(ctx, src, false, 1)
	if err != nil {
		t.Fatalf("%s/%s decode: %v", name, p.name, err)
	}
	return out
}

// encodeFixture loads uncompressed pixels and encodes them through p.
func encodeFixture(ctx context.Context, t *testing.T, p profile, name string) frame {
	t.Helper()
	j := job{profile: p, fixture: name, encode: true}
	out, _, err := j.measureGo(ctx, loadFrame(ctx, t, name), true, 1)
	if err != nil {
		t.Fatalf("%s/%s encode: %v", name, p.name, err)
	}
	return out
}

// TestInteropDecodeReferenceStreams decodes each reference-produced stream and
// compares reconstructed pixels against a pinned hash.
func TestInteropDecodeReferenceStreams(t *testing.T) {
	ctx := context.Background()
	for _, want := range frozenDecode {
		want := want
		t.Run(want.fixture+"/"+want.codec, func(t *testing.T) {
			out := decodeFixture(ctx, t, profileByName(t, want.codec), want.fixture)
			got := digestHex(out.data)
			if want.sha256 == "" {
				t.Logf("decoded %d bytes -> %s", len(out.data), got)
				return
			}
			if got != want.sha256 {
				t.Errorf("decoded pixel hash = %s, want %s", got, want.sha256)
			}
		})
	}
}

// TestInteropEncodeBytesFrozen encodes each fixture and compares the produced
// codestream against a pinned hash.
func TestInteropEncodeBytesFrozen(t *testing.T) {
	ctx := context.Background()
	for _, want := range frozenEncode {
		want := want
		t.Run(want.fixture+"/"+want.codec, func(t *testing.T) {
			out := encodeFixture(ctx, t, profileByName(t, want.codec), want.fixture)
			if !out.compressed {
				t.Fatalf("encoder did not produce a compressed frame")
			}
			got := digestHex(out.data)
			if want.sha256 == "" {
				t.Logf("encoded %d bytes -> %s", len(out.data), got)
				return
			}
			if got != want.sha256 {
				t.Errorf("encoded codestream hash = %s, want %s", got, want.sha256)
			}
		})
	}
}

// TestInteropDecodeIsStable decodes each reference stream twice and requires an
// identical result, catching state that leaks across calls.
func TestInteropDecodeIsStable(t *testing.T) {
	ctx := context.Background()
	for _, want := range frozenDecode {
		want := want
		t.Run(want.fixture+"/"+want.codec, func(t *testing.T) {
			p := profileByName(t, want.codec)
			first := decodeFixture(ctx, t, p, want.fixture)
			second := decodeFixture(ctx, t, p, want.fixture)
			if !bytes.Equal(first.data, second.data) {
				t.Fatalf("two decodes of %s disagree", want.fixture)
			}
		})
	}
}

// TestInteropEncodeDecodeRoundTrip requires exact reconstruction for lossless
// syntaxes after this module's own encode.
func TestInteropEncodeDecodeRoundTrip(t *testing.T) {
	ctx := context.Background()
	for _, want := range frozenEncode {
		if !losslessProfiles[want.codec] {
			continue
		}
		want := want
		t.Run(want.fixture+"/"+want.codec, func(t *testing.T) {
			p := profileByName(t, want.codec)
			encoded := encodeFixture(ctx, t, p, want.fixture)
			j := job{profile: p, fixture: want.fixture}
			rebuilt, _, err := j.measureGo(ctx, encoded.owned(), false, 1)
			if err != nil {
				t.Fatalf("decode re-encoded stream: %v", err)
			}
			original := loadFrame(ctx, t, want.fixture)
			if !bytes.Equal(original.data, rebuilt.data) {
				t.Errorf("lossless round trip changed pixels (%d -> %d bytes)",
					len(original.data), len(rebuilt.data))
			}
		})
	}
}

// TestInteropCoverageMatchesProfiles fails when a profile's encode/decode
// fixtures are not represented above, so the matrix cannot silently drift.
func TestInteropCoverageMatchesProfiles(t *testing.T) {
	covered := map[string]bool{}
	for _, r := range frozenDecode {
		covered[r.fixture+"|"+r.codec+"|decode"] = true
	}
	for _, r := range frozenEncode {
		covered[r.fixture+"|"+r.codec+"|encode"] = true
	}
	for _, p := range profiles() {
		for _, name := range p.encode {
			key := name + "|" + p.name + "|encode"
			if !covered[key] {
				t.Errorf("profile %q encodes %q but no frozen record covers it", p.name, name)
			}
		}
		for _, name := range p.decode {
			key := name + "|" + p.name + "|decode"
			if !covered[key] {
				t.Errorf("profile %q decodes %q but no frozen record covers it", p.name, name)
			}
		}
	}
}

var _ = fmt.Sprintf
