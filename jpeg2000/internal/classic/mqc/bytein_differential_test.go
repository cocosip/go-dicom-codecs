package mqc

import (
	"testing"
)

// The decoder loads four bytes at once whenever none of them is 0xFF. That
// shortcut was dead for a while because its SWAR predicate grouped as
// (^word) - (0x01010101 & word & 0x80808080), which only holds for a word of
// four 0xFF bytes, so the decoder always took the byte-at-a-time path. These
// tests keep the two paths tied together: the predicate must agree with a byte
// loop, and a decoder that takes the shortcut must make exactly the same
// decisions as the byte-at-a-time reference below on the same stream.

// The context labels the Tier-1 coder installs before a block starts.
const (
	numContexts = 19
	ctxZero     = 0
	ctxRL       = 17
	ctxUni      = 18
)

// noFFBytes reports whether no byte of the big-endian word is 0xFF, computed
// the obvious way.
func noFFBytes(word uint32) bool {
	return word&0xFF != 0xFF && word>>8&0xFF != 0xFF && word>>16&0xFF != 0xFF && word>>24 != 0xFF
}

// hasFF is the decoder's SWAR predicate.
func hasFF(word uint32) bool { return (^word-0x01010101)&word&0x80808080 != 0 }

func TestByteInFastPathPredicate(t *testing.T) {
	byteValues := []uint32{0x00, 0x01, 0x02, 0x7E, 0x7F, 0x80, 0x81, 0x8F, 0x90, 0xFE, 0xFF}
	for _, b0 := range byteValues {
		for _, b1 := range byteValues {
			for _, b2 := range byteValues {
				for _, b3 := range byteValues {
					word := b0<<24 | b1<<16 | b2<<8 | b3
					if got, want := !hasFF(word), noFFBytes(word); got != want {
						t.Fatalf("hasFF(%08x) = %v, want no 0xFF byte = %v", word, !got, want)
					}
				}
			}
		}
	}
	// Borrow propagation across a run of zero bytes must not invent a 0xFF.
	state := uint32(0x9E3779B9)
	for i := 0; i < 200000; i++ {
		state = state*1664525 + 1013904223
		word := state
		if i%3 == 0 {
			// Bias towards zeros and 0xFF so borrow chains are exercised.
			word &^= 0x00FF00FF
		}
		if i%7 == 0 {
			word |= 0xFF000000
		}
		if got, want := !hasFF(word), noFFBytes(word); got != want {
			t.Fatalf("hasFF(%08x) = %v, want no 0xFF byte = %v", word, !got, want)
		}
	}
}

// slowDecoder is the byte-at-a-time MQ decoder, written to the same state
// machine as MQDecoder but with no multi-byte shortcut.
type slowDecoder struct {
	data     []byte
	bp       int
	a        uint32
	c        uint64
	ct       int
	contexts []uint8
}

func newSlowDecoder(data []byte, numContexts int) *slowDecoder {
	buf := make([]byte, len(data)+2)
	copy(buf, data)
	buf[len(data)] = 0xFF
	buf[len(data)+1] = 0xFF
	d := &slowDecoder{data: buf, a: 0x8000, contexts: make([]uint8, numContexts)}
	if len(data) == 0 {
		d.c = 0xFF << 48
	} else {
		d.c = uint64(buf[0]) << 48
	}
	d.bytein()
	d.c <<= 7
	d.ct -= 7
	d.a = 0x8000
	return d
}

func (d *slowDecoder) bytein() {
	next := d.data[d.bp+1]
	if d.data[d.bp] == 0xFF {
		if next > 0x8F {
			d.c += 0xFF << 40
			d.ct = 8
			return
		}
		d.bp++
		d.c += uint64(next) << 41
		d.ct = 7
		return
	}
	d.bp++
	d.c += uint64(next) << 40
	d.ct = 8
}

func (d *slowDecoder) renormd() {
	shift := 0
	for d.a&0x8000 == 0 {
		d.a <<= 1
		shift++
	}
	remaining := shift
	for remaining > d.ct {
		d.c <<= uint(d.ct)
		remaining -= d.ct
		d.bytein()
	}
	d.c <<= uint(remaining)
	d.ct -= remaining
}

func (d *slowDecoder) decode(contextID int) int {
	s := mqDecoderStates[d.contexts[contextID]]
	qe := uint32(uint16(s))
	mps := int(s>>16) & 1
	a := d.a - qe
	if d.c < uint64(qe)<<48 {
		d.a = qe
		if a < qe {
			d.contexts[contextID] = uint8(s >> 17)
			d.renormd()
			return mps
		}
		d.contexts[contextID] = uint8(s >> 25)
		d.renormd()
		return mps ^ 1
	}
	d.c -= uint64(qe) << 48
	if a >= 0x8000 {
		d.a = a
		return mps
	}
	d.a = a
	if a < qe {
		d.contexts[contextID] = uint8(s >> 25)
		d.renormd()
		return mps ^ 1
	}
	d.contexts[contextID] = uint8(s >> 17)
	d.renormd()
	return mps
}

// byteinStreams are the codestreams whose byte patterns matter to bytein: the
// four-byte load is skipped for 0xFF, for a 0xFF-terminated byte stuffing case,
// and near the end of the stream.
func byteinStreams() map[string][]byte {
	streams := map[string][]byte{}

	build := func(fill func(i int) byte, n int) []byte {
		out := make([]byte, n)
		for i := range out {
			out[i] = fill(i)
		}
		return out
	}
	streams["all-ff"] = build(func(int) byte { return 0xFF }, 96)
	streams["all-zero"] = build(func(int) byte { return 0 }, 96)
	streams["ff-zero-pairs"] = build(func(i int) byte {
		if i%2 == 0 {
			return 0xFF
		}
		return 0x00
	}, 96)
	streams["zero-ff-pairs"] = build(func(i int) byte {
		if i%2 == 0 {
			return 0x00
		}
		return 0xFF
	}, 96)
	streams["high-bit"] = build(func(i int) byte { return byte(0x80 | i&0x7F) }, 96)
	streams["ff-stuffing"] = build(func(i int) byte {
		switch i % 4 {
		case 0:
			return 0xFF
		case 1:
			return 0x8F
		case 2:
			return 0xFF
		default:
			return 0x90
		}
	}, 96)
	streams["ff-runs"] = build(func(i int) byte {
		if (i/7)%2 == 0 {
			return 0xFF
		}
		return byte(i * 37)
	}, 128)
	streams["zero-runs"] = build(func(i int) byte {
		if (i/5)%2 == 0 {
			return 0
		}
		return byte(0xC0 + i)
	}, 128)

	state := uint32(0x1234567)
	random := func(n int, ffBias int) []byte {
		out := make([]byte, n)
		for i := range out {
			state = state*1664525 + 1013904223
			if ffBias > 0 && int(state>>24)%ffBias == 0 {
				out[i] = 0xFF
			} else {
				out[i] = byte(state >> 16)
			}
		}
		return out
	}
	streams["random"] = random(256, 0)
	streams["random-ff"] = random(256, 3)
	streams["short"] = []byte{0x12, 0x00}
	streams["short-ff"] = []byte{0xFF, 0x00, 0xFF, 0x91, 0x00}
	return streams
}

// TestByteInDifferentialDecisions decodes the same pseudorandom context
// sequence with the production decoder and with the byte-at-a-time reference
// and requires every decision to match. The fast and slow paths leave the code
// register at different lookahead depths, so the decisions are the contract.
func TestByteInDifferentialDecisions(t *testing.T) {
	const decisions = 20000
	sequence := make([]int, decisions)
	state := uint32(0x9E3779B9)
	for i := range sequence {
		state = state*1664525 + 1013904223
		sequence[i] = int(state>>13) % numContexts
	}

	for name, stream := range byteinStreams() {
		stream := stream
		t.Run(name, func(t *testing.T) {
			fast := NewMQDecoder(stream, numContexts)
			fast.SetContextState(ctxUni, 46)
			fast.SetContextState(ctxRL, 3)
			fast.SetContextState(ctxZero, 4)

			slow := newSlowDecoder(stream, numContexts)
			slow.contexts[ctxUni] = 46
			slow.contexts[ctxRL] = 3
			slow.contexts[ctxZero] = 4

			ones := 0
			for i, ctx := range sequence {
				got := fast.Decode(ctx)
				want := slow.decode(ctx)
				if got != want {
					t.Fatalf("%s: decision %d on context %d = %d, byte-at-a-time reference says %d", name, i, ctx, got, want)
				}
				if got != 0 {
					ones++
				}
			}
			if ones == 0 || ones == len(sequence) {
				t.Fatalf("%s: %d of %d decisions were one, the stream carries no information", name, ones, len(sequence))
			}
		})
	}
}

// TestByteInTakesFastPath pins the shortcut to being live: on a buffer with no
// 0xFF in the next four bytes one bytein call must consume four bytes.
func TestByteInTakesFastPath(t *testing.T) {
	stream := []byte{0x10, 0x20, 0x30, 0x40, 0x50, 0x60, 0x70, 0x80, 0x12, 0x34}
	mqc := NewMQDecoder(stream, numContexts)
	// init consumes data[0] and calls bytein once at bp 0. Four bytes enter
	// together, so bp lands on 4 and ct keeps 32-7 bits; the byte-at-a-time
	// path would leave bp = 1 and ct = 1.
	if mqc.ct != 25 || mqc.bp != 4 {
		t.Fatalf("after init: bp = %d, ct = %d, want bp = 4, ct = 25", mqc.bp, mqc.ct)
	}
}

// TestByteInStopsOnFF pins the guard: a 0xFF among the four pending bytes keeps
// the decoder on the byte-at-a-time path.
func TestByteInStopsOnFF(t *testing.T) {
	stream := []byte{0x10, 0x20, 0xFF, 0x40, 0x50, 0x60}
	mqc := NewMQDecoder(stream, numContexts)
	if mqc.bp != 1 {
		t.Fatalf("bp after init = %d, want 1 (one ordinary byte before the 0xFF)", mqc.bp)
	}
}
