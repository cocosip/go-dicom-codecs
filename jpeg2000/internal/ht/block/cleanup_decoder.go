package block

import (
	"encoding/binary"
	"fmt"
	"math/bits"
	"sync"

	"github.com/cocosip/go-dicom-codecs/jpeg2000/internal/j2ksimd"
	"github.com/cocosip/go-dicom-codecs/jpeg2000/internal/planepool"
)

type melReader struct {
	data    []byte
	pos     int
	size    int
	unstuff bool
	tmp     uint64 // pending bits, most significant first at bit 63
	bits    int
	state   int // MEL state k
}

func newMELReader(data []byte) *melReader {
	return &melReader{data: data, size: len(data) - 1}
}

func (m *melReader) getRun() int {
	if m.bits < 6 {
		m.fill()
	}
	eval := MelE[m.state]
	run := 0
	if m.tmp>>63 != 0 {
		run = ((1 << eval) - 1) << 1
		m.tmp <<= 1
		m.bits--
		if m.state < 12 {
			m.state++
		}
		return run
	}
	m.tmp <<= 1
	m.bits--
	for i := 0; i < eval; i++ {
		run = (run << 1) | int(m.tmp>>63)
		m.tmp <<= 1
		m.bits--
	}
	if m.state > 0 {
		m.state--
	}
	return (run << 1) + 1
}

// fill appends up to 32 code bits to the window. A byte contributes seven bits
// when the byte before it was 0xFF, and past the end of the segment the reader
// supplies 0xFF, which are all-ones payload bits. getRun only calls it with
// fewer than six bits left, so the new bits always fit the 64-bit window.
func (m *melReader) fill() {
	v := uint32(0xFFFFFFFF)
	if m.size > 4 {
		v = binary.LittleEndian.Uint32(m.data[m.pos:])
		m.pos += 4
		m.size -= 4
	} else if m.size > 0 {
		shift := uint(0)
		for m.size > 1 {
			v = v&^(0xFF<<shift) | uint32(m.data[m.pos])<<shift
			m.pos++
			m.size--
			shift += 8
		}
		// The last MEL byte is terminated with ones.
		v = v&^(0xFF<<shift) | uint32(m.data[m.pos]|0x0F)<<shift
		m.pos++
		m.size--
	}

	b := uint64(v & 0xFF)
	n := uint(8)
	if m.unstuff {
		b &= 0x7F
		n = 7
	}
	for i := uint(1); i < 4; i++ {
		cur := uint64((v >> (8 * i)) & 0xFF)
		drop := byte(v>>(8*(i-1))) == 0xFF
		if drop {
			cur &= 0x7F
			b = b << 7
			n += 7
		} else {
			b = b << 8
			n += 8
		}
		b |= cur
	}
	m.unstuff = byte(v>>24) == 0xFF
	m.tmp |= b << uint(64-m.bits-int(n))
	m.bits += int(n)
}

type msReader struct {
	dec *MagSgnDecoder
}

func newMSReader(data []byte) *msReader {
	return &msReader{dec: NewMagSgnDecoder(data)}
}

func (m *msReader) fetch(n int) uint32 {
	v, _ := m.dec.readBits(n)
	return uint32(v)
}

func decodeCleanup(codeblock []byte, width, height, kmax, missingMSBs int) ([]int32, error) {
	return decodeCleanupWithMode(codeblock, width, height, kmax, missingMSBs, false)
}

func decodeCleanupWithMode(codeblock []byte, width, height, kmax, missingMSBs int, irreversible bool) ([]int32, error) {
	if len(codeblock) == 0 {
		return planepool.AcquireBlock(width * height), nil
	}
	if kmax <= 0 {
		return nil, fmt.Errorf("missing HTJ2K Kmax")
	}
	if missingMSBs < 0 {
		return nil, fmt.Errorf("invalid HTJ2K missing MSBs: %d", missingMSBs)
	}
	if missingMSBs >= 30 {
		return nil, fmt.Errorf("unsupported HTJ2K missing MSBs: %d", missingMSBs)
	}

	magsgnData, cleanupData, err := parseStandardSegments(codeblock)
	if err != nil {
		return nil, err
	}

	p := uint(30 - missingMSBs)
	// One [inf, U] pair per quad, padded to a whole 16-column vector group plus
	// eight quads so a group load can run past the last quad of a row.
	sstr := scratchStride(width)

	need := sstr*((height+1)/2+1) + 8
	scratchPtr := scratchPool.Get().(*[]uint16)
	scratch := *scratchPtr
	if cap(scratch) < need {
		scratch = make([]uint16, need)
	}
	scratch = scratch[:need]
	clear(scratch)
	*scratchPtr = scratch
	defer scratchPool.Put(scratchPtr)

	cbPtr := msOutPool.Get().(*[]uint32)
	cb := *cbPtr
	if cap(cb) < width*height {
		cb = make([]uint32, width*height)
	}
	cb = cb[:width*height]
	*cbPtr = cb
	defer msOutPool.Put(cbPtr)

	mel := newMELReader(cleanupData)
	reverse := &reverseBitReader{data: cleanupData}
	state := cleanupState{mel: mel, rev: reverse, run: mel.getRun()}
	decodeInitialRow(scratch, width, &state)
	initialSentinel := ((width + 3) / 4) * 4
	scratch[initialSentinel+0] = 0
	scratch[initialSentinel+1] = 0

	decodeRemainingRows(scratch, width, height, sstr, &state)

	if err := decodeScratchMagSgn(magsgnData, scratch, cb, width, height, sstr, p, missingMSBs); err != nil {
		return nil, err
	}

	// Every element below is written, so the block does not need clearing.
	out := planepool.AcquireBlockDirty(width * height)
	shift := 0
	if !irreversible {
		shift = 31 - kmax
	}
	j2ksimd.UnpackMagSgn(out, cb, shift)
	return out, nil
}

// The per-code-block scratch buffers are not retained past the decode, so a
// pool keeps a stream of small blocks from churning the heap.
var (
	scratchPool = sync.Pool{New: func() any { s := make([]uint16, 0, 4096); return &s }}
	msOutPool   = sync.Pool{New: func() any { s := make([]uint32, 0, 4096); return &s }}
	vnPool      = sync.Pool{New: func() any { s := make([]uint32, 0, 1024); return &s }}
	wordPool    = sync.Pool{New: func() any { s := make([]uint32, 0, 1024); return &s }}
)

// scratchStride returns the [inf, U] scratch stride, in uint16 entries, for one
// row pair of an image width samples wide. One quad pair is four entries, so
// the stride rounds the width up to whole 16-column vector groups and then
// leaves eight quads of slack for a group load that starts at the last quad.
func scratchStride(width int) int {
	return ((width + 15) &^ 15) + 8
}

type cleanupState struct {
	mel *melReader
	rev *reverseBitReader
	run int
}

func (s *cleanupState) applyZeroRun(entry VLCLookupEntry) VLCLookupEntry {
	s.run -= 2
	if s.run != -1 {
		entry = 0
	}
	if s.run < 0 {
		s.run = s.mel.getRun()
	}
	return entry
}

func decodeInitialRow(scratch []uint16, width int, state *cleanupState) {
	rev := state.rev
	cq := 0
	var word uint32
	for x, sp := 0, 0; x < width; sp += 4 {
		word = rev.fetch()
		t0 := VLCLookupTable0[cq+int(word&0x7F)]
		if cq == 0 {
			t0 = state.applyZeroRun(t0)
		}
		scratch[sp] = uint16(t0)
		x += 2
		cq = int(((t0 & 0x10) << 3) | ((t0 & 0xE0) << 2))
		word = rev.advance(uint32(t0 & 0x7))

		t1 := VLCLookupTable0[cq+int(word&0x7F)]
		if cq == 0 && x < width {
			t1 = state.applyZeroRun(t1)
		}
		if x >= width {
			t1 = 0
		}
		scratch[sp+2] = uint16(t1)
		x += 2
		cq = int(((t1 & 0x10) << 3) | ((t1 & 0xE0) << 2))
		word = rev.advance(uint32(t1 & 0x7))

		uvlcMode := int((t0&0x8)<<3) | int((t1&0x8)<<4)
		if uvlcMode == 0 {
			scratch[sp+1] = 1
			scratch[sp+3] = 1
			continue
		}
		if uvlcMode == 0xC0 {
			state.run -= 2
			if state.run == -1 {
				uvlcMode += 0x40
			}
			if state.run < 0 {
				state.run = state.mel.getRun()
			}
		}
		u0, u1 := decodeUVLC(uvlcMode, rev, &word)
		scratch[sp+1] = uint16(1 + u0)
		scratch[sp+3] = uint16(1 + u1)
	}
}

func decodeRemainingRows(scratch []uint16, width, height, sstr int, state *cleanupState) {
	rev := state.rev
	mel := state.mel
	run := state.run
	// The reader window and the MEL run live in registers here. The reader is
	// only synced when the window drops below 32 bits, which is what a per-quad
	// fetch and advance did through the struct.
	tmp, num := rev.tmp, rev.num

	for y := 2; y < height; y += 2 {
		cq := 0
		sp := (y >> 1) * sstr
		for x := 0; x < width; sp += 4 {
			if num < 32 {
				rev.tmp, rev.num = tmp, num
				for rev.num < 32 && rev.pos >= 0 {
					rev.readChunk()
				}
				tmp, num = rev.tmp, rev.num
			}
			word := uint32(tmp)
			n0 := scratch[sp-sstr]
			n1 := scratch[sp-sstr+2]
			cq |= int((n0&0xA0)<<2) | int((n1&0x20)<<4)
			t0 := VLCLookupTable1[cq+int(word&0x7F)]
			if cq == 0 {
				run -= 2
				if run != -1 {
					t0 = 0
				}
				if run < 0 {
					run = mel.getRun()
				}
			}
			scratch[sp] = uint16(t0)
			x += 2
			cq = int((t0&0x40)<<2) | int((t0&0x80)<<1)
			cq |= int(n0 & 0x80)
			cq |= int((n1&0xA0)<<2) | int((scratch[sp-sstr+4]&0x20)<<4)
			tmp, num = advanceWindow(tmp, num, int(t0&0x7))

			t1 := VLCLookupTable1[cq+int(uint32(tmp)&0x7F)]
			if cq == 0 && x < width {
				run -= 2
				if run != -1 {
					t1 = 0
				}
				if run < 0 {
					run = mel.getRun()
				}
			}
			if x >= width {
				t1 = 0
			}
			scratch[sp+2] = uint16(t1)
			x += 2
			cq = int((t1&0x40)<<2) | int((t1&0x80)<<1)
			cq |= int(n1 & 0x80)
			tmp, num = advanceWindow(tmp, num, int(t1&0x7))

			if uvlcMode := int((t0&0x8)<<3) | int((t1&0x8)<<4); uvlcMode != 0 {
				entry := UVLCTbl1[uvlcMode+int(uint32(tmp)&0x3F)]
				tmp, num = advanceWindow(tmp, num, entry.TotalPrefixLen())
				totalSuffix := entry.TotalSuffixLen()
				suffix := int(uint32(tmp) & uint32((1<<uint(totalSuffix))-1))
				tmp, num = advanceWindow(tmp, num, totalSuffix)
				u0SuffixLen := entry.U0SuffixLen()
				u0 := entry.U0Prefix() + (suffix & ((1 << uint(u0SuffixLen)) - 1))
				scratch[sp+1] = uint16(u0)
				scratch[sp+3] = uint16(entry.U1Prefix() + (suffix >> uint(u0SuffixLen)))
			}
		}
		scratch[sp] = 0
		scratch[sp+1] = 0
	}

	rev.tmp, rev.num = tmp, num
	state.run = run
}

// advanceWindow consumes n bits of the reader window. Consuming more than the
// window holds empties it, which is what the reader does past a truncated
// segment.
func advanceWindow(tmp uint64, num, n int) (uint64, int) {
	if n > num {
		return 0, 0
	}
	return tmp >> uint(n), num - n
}

// decodeUVLC reads one [U0, U1] pair for the first row pair of a block. Later
// row pairs decode it against the live window in decodeRemainingRows.
func decodeUVLC(mode int, rev *reverseBitReader, word *uint32) (int, int) {
	entry := UVLCTbl0[mode+int(*word&0x3F)]
	*word = rev.advance(uint32(entry.TotalPrefixLen()))
	totalSuffix := entry.TotalSuffixLen()
	tmp := int(*word & uint32((1<<uint(totalSuffix))-1))
	*word = rev.advance(uint32(totalSuffix))
	u0SuffixLen := entry.U0SuffixLen()
	u0 := entry.U0Prefix() + (tmp & ((1 << uint(u0SuffixLen)) - 1))
	u1 := entry.U1Prefix() + (tmp >> uint(u0SuffixLen))
	return u0, u1
}

// decodeMagSgnGroups unstuffs the MagSgn segment into payload words and hands
// the block to the eight-quad kernel. Past the last word the reader supplies
// all-ones bits, which is what the four appended fill words carry.
func decodeMagSgnGroups(magsgnData []byte, scratch []uint16, out []uint32, north []uint32, width, height, sstr int, p uint, mmsbp2 int) error {
	wordCount := (len(magsgnData) + 3) / 4
	if wordCount > width*height {
		wordCount = width * height
	}
	wordPtr := wordPool.Get().(*[]uint32)
	words := *wordPtr
	if cap(words) < wordCount+4 {
		words = make([]uint32, wordCount+4)
	}
	words = words[:wordCount+4]
	unstuffWords(magsgnData, wordCount, words)
	for i := wordCount; i < len(words); i++ {
		words[i] = 0xFFFFFFFF
	}
	*wordPtr = words
	defer wordPool.Put(wordPtr)

	if bad := j2ksimd.DecodeMagSgnGroups(out, width, scratch, sstr, words, wordCount*4, north, height, int32(p)); bad != 0 {
		return fmt.Errorf("HTJ2K U_q=%d exceeds missing_msbs+2=%d", bad, mmsbp2)
	}
	return nil
}

func decodeScratchMagSgn(magsgnData []byte, scratch []uint16, out []uint32, width, height, sstr int, p uint, missingMSBs int) error {
	mmsbp2 := missingMSBs + 2
	// A pooled buffer can hold the previous block's magnitudes, and an odd
	// width leaves the slot one past its last quad unwritten but read by kappa.
	vnPtr := vnPool.Get().(*[]uint32)
	vnScratch := *vnPtr
	if cap(vnScratch) < width+4 {
		vnScratch = make([]uint32, width+4)
	}
	vnScratch = vnScratch[:width+4]
	clear(vnScratch)
	*vnPtr = vnScratch
	defer vnPool.Put(vnPtr)

	// The vector kernel decodes whole 16-column groups of complete row pairs and
	// needs every field to fit one four-byte window: mn <= missingMSBs+2 <= 25.
	if j2ksimd.HasAVX2() && width%16 == 0 && height >= 2 && height%2 == 0 && missingMSBs <= 23 {
		return decodeMagSgnGroups(magsgnData, scratch, out, vnScratch, width, height, sstr, p, mmsbp2)
	}
	return decodeScratchMagSgnReader(magsgnData, scratch, out, vnScratch, width, height, sstr, p, mmsbp2)
}

// decodeScratchMagSgnReader is the byte-reader path. It shares its magnitude
// scratch with the vector kernel so both feed the same kappa row.
func decodeScratchMagSgnReader(magsgnData []byte, scratch []uint16, out []uint32, vnScratch []uint32, width, height, sstr int, p uint, mmsbp2 int) error {
	ms := newMSReader(magsgnData)

	prevVN := uint32(0)
	sp := 0
	vp := 0
	for x := 0; x < width; sp += 2 {
		inf := uint32(scratch[sp])
		uq := int(scratch[sp+1])
		if uq > mmsbp2 {
			return fmt.Errorf("HTJ2K U_q=%d exceeds missing_msbs+2=%d", uq, mmsbp2)
		}
		v0 := decodeSampleMS0(ms, inf, uq, p)
		out[x] = v0
		v1, v1vn := decodeSampleMS1(ms, inf, uq, p)
		if height > 1 {
			out[width+x] = v1
		}
		vnScratch[vp] = prevVN | v1vn
		prevVN = 0
		x++
		vp++
		if x >= width {
			vp++
			break
		}
		v2 := decodeSampleMS2(ms, inf, uq, p)
		out[x] = v2
		v3, v3vn := decodeSampleMS3(ms, inf, uq, p)
		if height > 1 {
			out[width+x] = v3
		}
		prevVN = v3vn
		x++
	}
	vnScratch[vp] = prevVN

	for y := 2; y < height; y += 2 {
		sp := (y >> 1) * sstr
		vp := 0
		prevVN = 0
		for x := 0; x < width; sp += 2 {
			inf := uint32(scratch[sp])
			uq := uint32(scratch[sp+1])
			gamma := inf & 0xF0
			gamma &= gamma - 0x10
			emax := uint32(bits.Len32((vnScratch[vp]|vnScratch[vp+1])|2) - 1)
			kappa := uint32(1)
			if gamma != 0 {
				kappa = emax
			}
			Uq := int(uq + kappa)
			if Uq > mmsbp2 {
				return fmt.Errorf("HTJ2K U_q=%d exceeds missing_msbs+2=%d", Uq, mmsbp2)
			}
			v0 := decodeSampleMS0(ms, inf, Uq, p)
			out[y*width+x] = v0
			v1, v1vn := decodeSampleMS1(ms, inf, Uq, p)
			if y+1 < height {
				out[(y+1)*width+x] = v1
			}
			vnScratch[vp] = prevVN | v1vn
			prevVN = 0
			x++
			vp++
			if x >= width {
				vp++
				break
			}
			v2 := decodeSampleMS2(ms, inf, Uq, p)
			out[y*width+x] = v2
			v3, v3vn := decodeSampleMS3(ms, inf, Uq, p)
			if y+1 < height {
				out[(y+1)*width+x] = v3
			}
			prevVN = v3vn
			x++
		}
		vnScratch[vp] = prevVN
	}

	return nil
}

type cleanupTrace struct {
	VLCVal   uint32
	T0       VLCLookupEntry
	T1       VLCLookupEntry
	UVLCMode int
	U0       int
	U1       int
}

func traceCleanupFirstPair(codeblock []byte) (cleanupTrace, error) {
	_, cleanupData, err := parseStandardSegments(codeblock)
	if err != nil {
		return cleanupTrace{}, err
	}
	mel := newMELReader(cleanupData)
	reverse := &reverseBitReader{data: cleanupData}
	run := mel.getRun()
	vlcVal := reverse.fetch()
	t0 := VLCLookupTable0[int(vlcVal&0x7F)]
	run -= 2
	if run != -1 {
		t0 = 0
	}
	if run < 0 {
		run = mel.getRun()
	}
	cq := int(((t0 & 0x10) << 3) | ((t0 & 0xE0) << 2))
	word := reverse.advance(uint32(t0 & 0x7))
	t1 := VLCLookupTable0[cq+int(word&0x7F)]
	if cq == 0 {
		run -= 2
		if run != -1 {
			t1 = 0
		}
	}
	word = reverse.advance(uint32(t1 & 0x7))
	uvlcMode := int((t0&0x8)<<3) | int((t1&0x8)<<4)
	if uvlcMode == 0xC0 {
		run -= 2
		if run == -1 {
			uvlcMode += 0x40
		}
		if run < 0 {
			_ = mel.getRun()
		}
	}
	u0, u1 := decodeUVLC(uvlcMode, reverse, &word)
	return cleanupTrace{
		VLCVal:   vlcVal,
		T0:       t0,
		T1:       t1,
		UVLCMode: uvlcMode,
		U0:       u0,
		U1:       u1,
	}, nil
}

// The four sample positions are separate functions so the shift amounts stay
// constant and each one inlines into the magnitude decode loop; the generic
// function took the bit index as a parameter and never inlined.
func decodeSampleMS0(ms *msReader, inf uint32, uq int, p uint) uint32 {
	if inf&0x10 == 0 {
		return 0
	}
	mn := uq - int((inf>>12)&1)
	msVal := ms.fetch(mn)
	vn := msVal&((1<<uint(mn))-1) | (((inf >> 8) & 1) << uint(mn)) | 1
	return (msVal << 31) | ((vn + 2) << (p - 1))
}

func decodeSampleMS1(ms *msReader, inf uint32, uq int, p uint) (uint32, uint32) {
	if inf&0x20 == 0 {
		return 0, 0
	}
	mn := uq - int((inf>>13)&1)
	msVal := ms.fetch(mn)
	vn := msVal&((1<<uint(mn))-1) | (((inf >> 9) & 1) << uint(mn)) | 1
	return (msVal << 31) | ((vn + 2) << (p - 1)), vn
}

func decodeSampleMS2(ms *msReader, inf uint32, uq int, p uint) uint32 {
	if inf&0x40 == 0 {
		return 0
	}
	mn := uq - int((inf>>14)&1)
	msVal := ms.fetch(mn)
	vn := msVal&((1<<uint(mn))-1) | (((inf >> 10) & 1) << uint(mn)) | 1
	return (msVal << 31) | ((vn + 2) << (p - 1))
}

func decodeSampleMS3(ms *msReader, inf uint32, uq int, p uint) (uint32, uint32) {
	if inf&0x80 == 0 {
		return 0, 0
	}
	mn := uq - int((inf>>15)&1)
	msVal := ms.fetch(mn)
	vn := msVal&((1<<uint(mn))-1) | (((inf >> 11) & 1) << uint(mn)) | 1
	return (msVal << 31) | ((vn + 2) << (p - 1)), vn
}
