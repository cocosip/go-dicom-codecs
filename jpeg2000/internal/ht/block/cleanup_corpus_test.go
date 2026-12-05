package block

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"testing"
)

// The cleanup pass encoder is validated against a synthetic corpus that walks
// every shape it must handle: odd and even code-block dimensions from 1x1 up to
// 128x128, the whole Kmax range, reversible and irreversible transfer, and
// coefficient patterns from all-zero to stuffing-heavy. The corpus output is
// frozen as one digest so any change to the byte stream, intentional or not,
// fails loudly. The SIMD differential test below reuses the same corpus to
// require that the vector extractor writes exactly the bytes the scalar one
// does on every case.

type cleanupCorpusCase struct {
	width, height int
	kmax          int
	irreversible  bool
	pattern       int
}

// cleanupCorpusCases returns the fixed 3360-case matrix: 16 shapes x 15 Kmax
// values x 2 transfers x 7 coefficient patterns.
func cleanupCorpusCases() []cleanupCorpusCase {
	shapes := [][2]int{
		{1, 1}, {2, 2}, {3, 5}, {4, 7}, {8, 8}, {15, 16},
		{16, 16}, {17, 17}, {31, 33}, {32, 31}, {63, 64}, {64, 64},
		{65, 63}, {127, 128}, {128, 127}, {128, 128},
	}
	kmaxs := []int{1, 2, 3, 4, 5, 7, 8, 11, 15, 16, 20, 24, 28, 29, 30}
	cases := make([]cleanupCorpusCase, 0, len(shapes)*len(kmaxs)*2*7)
	for _, shape := range shapes {
		for _, kmax := range kmaxs {
			for _, irreversible := range []bool{false, true} {
				for pattern := 0; pattern < 7; pattern++ {
					cases = append(cases, cleanupCorpusCase{
						width: shape[0], height: shape[1],
						kmax: kmax, irreversible: irreversible, pattern: pattern,
					})
				}
			}
		}
	}
	return cases
}

// cleanupCorpusData builds one case's coefficients. The reversible domain is
// [0, 2^kmax), which is what the shift in fillCodeblockWords expects; the
// irreversible domain is an already-quantised magnitude and is bounded by the
// 24-bit range a float32 quantiser produces, which also keeps the sweep fast.
// The patterns cover the coefficient stream shapes the pass special-cases: long
// insignificant runs, maximum magnitudes, sparse extremes, sign changes and a
// ramp that puts every exponent in play.
func cleanupCorpusData(c cleanupCorpusCase) []int32 {
	seed := uint32(c.width)*73856093 ^ uint32(c.height)*19349663 ^
		uint32(c.kmax)*83492791 ^ uint32(c.pattern)*2654435761
	if c.irreversible {
		seed ^= 0x5BD1E995
	}
	state := seed | 1
	next := func() uint32 {
		state ^= state << 13
		state ^= state >> 17
		state ^= state << 5
		return state
	}
	maxMag := uint32(1) << uint(c.kmax)
	if c.irreversible {
		maxMag = 1 << 24
	}
	data := make([]int32, c.width*c.height)
	for i := range data {
		var mag uint32
		switch c.pattern {
		case 0: // all zero: the block may not encode at all
			mag = 0
		case 1: // every sample at the top of the range
			mag = maxMag - 1
		case 2: // half zero, half maximum: long MEL runs
			if next()&1 == 0 {
				mag = 0
			} else {
				mag = maxMag - 1
			}
		case 3: // tiny magnitudes: many remaining bit planes
			if next()&1 == 0 {
				mag = 0
			} else {
				mag = 1 + next()%3
			}
		case 4: // full random range
			mag = next() % maxMag
		case 5: // sparse extremes
			if next()%16 != 0 {
				mag = 0
			} else {
				mag = maxMag - 1
			}
		case 6: // ramp: every exponent and both signs
			mag = uint32(i) % maxMag
		}
		if next()&1 == 0 && mag != 0 {
			data[i] = -int32(mag)
		} else {
			data[i] = int32(mag)
		}
	}
	return data
}

func encodeCleanupCorpusCase(c cleanupCorpusCase) ([]byte, error) {
	h := NewEncoder(c.width, c.height)
	h.SetKMax(c.kmax)
	h.SetIrreversible(c.irreversible)
	return h.Encode(cleanupCorpusData(c), 1, 0)
}

// cleanupCorpusDigest hashes every case's name and encoded bytes. It is the
// frozen value produced by the scalar encoder this change was measured against.
const cleanupCorpusDigest = "be16ac3d26d335983ca18a79d11539d2444a8ff8f1a52e233930f8c636cd4f66"

func TestCleanupCorpusFrozen(t *testing.T) {
	digest := sha256.New()
	var length [8]byte
	for _, c := range cleanupCorpusCases() {
		out, err := encodeCleanupCorpusCase(c)
		if err != nil {
			t.Fatalf("%dx%d kmax=%d irr=%t pattern=%d: %v",
				c.width, c.height, c.kmax, c.irreversible, c.pattern, err)
		}
		header := fmt.Sprintf("%dx%d;%d;%t;%d;", c.width, c.height, c.kmax, c.irreversible, c.pattern)
		digest.Write([]byte(header))
		binary.LittleEndian.PutUint64(length[:], uint64(len(out)))
		digest.Write(length[:])
		digest.Write(out)
	}
	got := hex.EncodeToString(digest.Sum(nil))
	if got != cleanupCorpusDigest {
		t.Fatalf("cleanup corpus digest = %s, want %s", got, cleanupCorpusDigest)
	}
}

// TestCleanupCorpusSIMDMatchesScalar is the differential check: every corpus
// case must produce the same codestream through the AVX2 two-quad extractor
// and the scalar one. It exercises the vector path for every interior pair and
// the scalar path for the odd edges, including the shapes where the two rows or
// the right-hand quad do not exist.
func TestCleanupCorpusSIMDMatchesScalar(t *testing.T) {
	if !quadPairAvailable {
		t.Skip("AVX2 quad-pair kernel is not available on this CPU")
	}
	defer func() { useQuadPair = true }()
	for _, c := range cleanupCorpusCases() {
		useQuadPair = false
		want, err := encodeCleanupCorpusCase(c)
		if err != nil {
			t.Fatalf("%dx%d kmax=%d irr=%t pattern=%d (scalar): %v",
				c.width, c.height, c.kmax, c.irreversible, c.pattern, err)
		}
		useQuadPair = true
		got, err := encodeCleanupCorpusCase(c)
		if err != nil {
			t.Fatalf("%dx%d kmax=%d irr=%t pattern=%d (vector): %v",
				c.width, c.height, c.kmax, c.irreversible, c.pattern, err)
		}
		if !bytes.Equal(got, want) {
			t.Fatalf("%dx%d kmax=%d irr=%t pattern=%d: vector codestream differs from scalar\nvector: % X\nscalar: % X",
				c.width, c.height, c.kmax, c.irreversible, c.pattern, got, want)
		}
	}
}
