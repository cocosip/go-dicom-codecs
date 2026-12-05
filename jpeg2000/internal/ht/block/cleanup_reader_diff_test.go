package block

import (
	"math/rand"
	"testing"
)

// The scalar readers below are the pre-optimisation implementations, kept here
// as references. The word refilled reverse reader and the table driven MEL
// state machine must produce the same code words, runs and state transitions
// for the same bytes, including every stuffing pattern and every MEL state.

type refMELReader struct {
	data    []byte
	pos     int
	size    int
	unstuff bool
	k       int
	numRuns int
	runs    uint64
	bitBuf  []uint8
}

func newRefMELReader(data []byte) *refMELReader {
	return &refMELReader{data: data, size: len(data) - 1}
}

func (m *refMELReader) getRun() int {
	if m.numRuns == 0 {
		m.decodeMore()
	}
	if m.numRuns == 0 {
		return 1 << 30
	}
	run := int(m.runs & 0x7F)
	m.runs >>= 7
	m.numRuns--
	return run
}

func (m *refMELReader) decodeMore() {
	for m.numRuns < 8 {
		eval := MelE[m.k]
		run := 0
		lead := m.readBit()
		if lead == 1 {
			run = (1 << eval) - 1
			if m.k < 12 {
				m.k++
			}
			run <<= 1
		} else {
			for i := 0; i < eval; i++ {
				run = (run << 1) | int(m.readBit())
			}
			if m.k > 0 {
				m.k--
			}
			run = (run << 1) + 1
		}
		shift := uint(m.numRuns * 7)
		m.runs &^= uint64(0x3F) << shift
		m.runs |= uint64(run) << shift
		m.numRuns++
	}
}

func (m *refMELReader) readBit() uint8 {
	for len(m.bitBuf) == 0 {
		if m.size <= 0 {
			return 1
		}
		d := byte(0xFF)
		if m.pos < len(m.data) {
			d = m.data[m.pos]
			m.pos++
			if m.size == 1 {
				d |= 0x0F
			}
			m.size--
		}
		validBits := 8
		if m.unstuff {
			validBits = 7
		}
		for i := validBits - 1; i >= 0; i-- {
			m.bitBuf = append(m.bitBuf, (d>>uint(i))&1)
		}
		m.unstuff = d == 0xFF
	}
	b := m.bitBuf[0]
	m.bitBuf = m.bitBuf[1:]
	return b
}

type refReverseBits struct {
	data     []byte
	pos      int
	tmp      uint64
	num      int
	unstuff  bool
	initDone bool
}

func (r *refReverseBits) init() bool {
	if r.initDone {
		return true
	}
	r.initDone = true
	if len(r.data) < 2 {
		return false
	}
	r.pos = len(r.data) - 2
	d := r.data[r.pos]
	r.pos--
	r.tmp = uint64(d >> 4)
	r.num = 4
	if (r.tmp & 0x7) == 0x7 {
		r.num--
	}
	r.unstuff = (d | 0x0F) > 0x8F
	r.readChunk()
	return true
}

func (r *refReverseBits) readChunk() {
	if r.num > 32 {
		return
	}
	var val uint32
	shift := 24
	for i := 0; i < 4 && r.pos >= 0; i++ {
		val |= uint32(r.data[r.pos]) << uint(shift)
		r.pos--
		shift -= 8
	}

	tmp := val >> 24
	bits := 8
	if r.unstuff && ((val>>24)&0x7F) == 0x7F {
		bits = 7
	}
	unstuff := (val >> 24) > 0x8F

	tmp |= ((val >> 16) & 0xFF) << uint(bits)
	if unstuff && ((val>>16)&0x7F) == 0x7F {
		bits += 7
	} else {
		bits += 8
	}
	unstuff = ((val >> 16) & 0xFF) > 0x8F

	tmp |= ((val >> 8) & 0xFF) << uint(bits)
	if unstuff && ((val>>8)&0x7F) == 0x7F {
		bits += 7
	} else {
		bits += 8
	}
	unstuff = ((val >> 8) & 0xFF) > 0x8F

	tmp |= (val & 0xFF) << uint(bits)
	if unstuff && (val&0x7F) == 0x7F {
		bits += 7
	} else {
		bits += 8
	}
	r.unstuff = (val & 0xFF) > 0x8F

	r.tmp |= uint64(tmp) << uint(r.num)
	r.num += bits
}

func (r *refReverseBits) readMore(minBits int) {
	if !r.init() {
		return
	}
	for r.num < minBits && r.pos >= 0 {
		r.readChunk()
	}
}

func (r *refReverseBits) peek() uint32 {
	r.readMore(32)
	return uint32(r.tmp)
}

func (r *refReverseBits) advance(n int) {
	if n <= 0 {
		return
	}
	r.readMore(n)
	if n > r.num {
		r.tmp = 0
		r.num = 0
		return
	}
	r.tmp >>= uint(n)
	r.num -= n
}

// melTestStreams covers the stuffing boundary (0xFF, 0x7F, 0x90-0x9F), the
// termination byte, short segments and pseudo-random payloads.
func melTestStreams() [][]byte {
	streams := [][]byte{
		{},
		{0x00},
		{0x00, 0x00},
		{0xFF, 0xFF},
		{0xFF, 0x7F, 0xFF, 0x7F},
		{0x7F, 0xFF, 0x80, 0x01},
		{0x90, 0xFF, 0x91, 0xFF, 0x9F, 0xFF},
		{0xFF, 0xFF, 0xFF, 0xFF, 0xFF},
		{0x00, 0xFF, 0x00, 0xFF, 0x00, 0xFF},
	}
	random := rand.New(rand.NewSource(7))
	for n := 2; n <= 24; n++ {
		for trial := 0; trial < 6; trial++ {
			data := make([]byte, n)
			for i := range data {
				switch trial % 3 {
				case 0:
					data[i] = byte(random.Intn(256))
				case 1:
					data[i] = byte(0x80 | random.Intn(128))
				case 2:
					if random.Intn(2) == 0 {
						data[i] = 0xFF
					} else {
						data[i] = byte(random.Intn(256))
					}
				}
			}
			streams = append(streams, data)
		}
	}
	return streams
}

func TestMELReaderMatchesReference(t *testing.T) {
	for _, data := range melTestStreams() {
		// Every MEL state is a starting point: the run code, the residual length
		// and the next state all depend on it.
		for state := 0; state < 13; state++ {
			ref := newRefMELReader(data)
			got := newMELReader(data)
			ref.k = state
			got.state = state
			for i := 0; i < 600; i++ {
				want, have := ref.getRun(), got.getRun()
				if want != have {
					t.Fatalf("data=% X state %d run %d = %d, want %d", data, state, i, have, want)
				}
			}
		}
	}
}

func reverseTestStreams() [][]byte {
	streams := [][]byte{
		{0x00, 0x00},
		{0x00, 0x10},
		{0xFF, 0x8F},
		{0x7F, 0x9F},
		{0xFF, 0xFF},
		{0xFF, 0x7F, 0xFF, 0x7F, 0xFF, 0x7F},
		{0x90, 0x91, 0x92, 0x93, 0x94, 0x95, 0x96, 0x97},
		{0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF},
		{0x01, 0x00, 0x7F, 0x80, 0xFF, 0x00, 0x9F, 0x60},
	}
	random := rand.New(rand.NewSource(11))
	for n := 2; n <= 21; n++ {
		for trial := 0; trial < 8; trial++ {
			data := make([]byte, n)
			for i := range data {
				switch trial % 4 {
				case 0:
					data[i] = byte(random.Intn(256))
				case 1:
					data[i] = byte(0x80 | random.Intn(128))
				case 2:
					if random.Intn(3) == 0 {
						data[i] = 0xFF
					} else {
						data[i] = byte(random.Intn(256))
					}
				case 3:
					data[i] = byte(0x7F + random.Intn(0x11))
				}
			}
			streams = append(streams, data)
		}
	}
	return streams
}

func TestReverseReaderMatchesReference(t *testing.T) {
	lengths := []int{0, 1, 2, 3, 4, 5, 6, 7, 8, 10, 12}
	for _, data := range reverseTestStreams() {
		ref := &refReverseBits{data: data}
		got := &reverseBitReader{data: data}
		for step := 0; step < 2000; step++ {
			wantWord, gotWord := ref.peek(), got.fetch()
			if wantWord != gotWord {
				t.Fatalf("data=% X step %d: fetch %#08x, want %#08x", data, step, gotWord, wantWord)
			}
			if uint32(got.tmp) != uint32(ref.tmp) || got.num != ref.num {
				t.Fatalf("data=% X step %d: window %#x/%d, want %#x/%d",
					data, step, uint32(got.tmp), got.num, uint32(ref.tmp), ref.num)
			}
			n := lengths[step%len(lengths)]
			ref.advance(n)
			got.advance(uint32(n))
			if uint32(got.tmp) != uint32(ref.tmp) || got.num != ref.num {
				t.Fatalf("data=% X step %d: after advance(%d) window %#x/%d, want %#x/%d",
					data, step, n, uint32(got.tmp), got.num, uint32(ref.tmp), ref.num)
			}
		}
	}
}

// cleanupRoundTripMatrix exercises sparse and dense blocks over odd and even
// widths so the MEL zero-run shortcuts and the row terminators both run.
func TestCleanupRoundTripMatrix(t *testing.T) {
	random := rand.New(rand.NewSource(23))
	for width := 1; width <= 20; width++ {
		for height := 1; height <= 9; height++ {
			for _, density := range []int{0, 1, 3, 50, 100} {
				coeffs := make([]int32, width*height)
				for i := range coeffs {
					if random.Intn(100) >= density {
						continue
					}
					v := int32(random.Intn(200) - 100)
					if v == 0 {
						v = 1
					}
					coeffs[i] = v
				}
				encoded, decoded := encodeDecodeCleanupForTest(t, width, height, coeffs)
				for i := range coeffs {
					if decoded[i] != coeffs[i] {
						t.Fatalf("%dx%d density %d: decoded[%d] = %d, want %d encoded=% X",
							width, height, density, i, decoded[i], coeffs[i], encoded)
					}
				}
			}
		}
	}
}
