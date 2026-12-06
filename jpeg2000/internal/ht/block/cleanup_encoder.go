package block

import (
	"fmt"
	"math/bits"

	"github.com/cocosip/go-dicom-codecs/jpeg2000/internal/j2ksimd"
)

// quadPairAvailable caches whether the AVX2 two-quad extractor can run on this
// CPU, and useQuadPair lets the differential test force the scalar path.
var (
	quadPairAvailable = j2ksimd.HasAVX2()
	useQuadPair       = true
)

type melWriter struct {
	buf           []byte
	tmp           int
	remainingBits int
	run           int
	k             int
	threshold     int
}

func newMELWriter() *melWriter {
	w := &melWriter{buf: make([]byte, 0, 192)}
	w.reset()
	return w
}

// reset returns the writer to the state a fresh one starts in, keeping the
// buffer it already grew.
func (m *melWriter) reset() {
	m.buf = m.buf[:0]
	m.tmp = 0
	m.remainingBits = 8
	m.run = 0
	m.k = 0
	m.threshold = 1
}

func (m *melWriter) encode(bit bool) {
	if !bit {
		m.run++
		if m.run >= m.threshold {
			m.emitBit(1)
			m.run = 0
			if m.k < 12 {
				m.k++
			}
			m.threshold = 1 << MelE[m.k]
		}
		return
	}

	m.emitBit(0)
	for t := MelE[m.k]; t > 0; {
		t--
		m.emitBit((m.run >> t) & 1)
	}
	m.run = 0
	if m.k > 0 {
		m.k--
	}
	m.threshold = 1 << MelE[m.k]
}

func (m *melWriter) emitBit(v int) {
	m.tmp = (m.tmp << 1) | (v & 1)
	m.remainingBits--
	if m.remainingBits == 0 {
		m.buf = append(m.buf, byte(m.tmp))
		if m.tmp == 0xFF {
			m.remainingBits = 7
		} else {
			m.remainingBits = 8
		}
		m.tmp = 0
	}
}

type vlcWriter struct {
	buf               []byte
	usedBits          int
	tmp               uint64
	lastGreaterThan8F bool
}

func newVLCWriter() *vlcWriter {
	v := &vlcWriter{}
	v.reset()
	return v
}

// reset returns the writer to the state a fresh one starts in, keeping the
// buffer it already grew.
func (v *vlcWriter) reset() {
	v.buf = append(v.buf[:0], 0xFF)
	v.usedBits = 4
	v.tmp = 0xF
	v.lastGreaterThan8F = true
}

func (v *vlcWriter) encode(cwd uint32, cwdLen int) {
	v.tmp |= uint64(cwd) << uint(v.usedBits)
	v.usedBits += cwdLen
	if v.usedBits < 32 {
		return
	}
	// Bit stuffing needs the low seven bits of a byte to be all ones, so a
	// span without such a byte can be copied out without inspecting the
	// preceding byte at all.
	word := uint32(v.tmp)
	inverted := ^word & 0x7F7F7F7F
	if (inverted-0x01010101)&^inverted&0x80808080 == 0 {
		v.buf = append(v.buf, byte(word), byte(word>>8), byte(word>>16), byte(word>>24))
		v.lastGreaterThan8F = word>>24 > 0x8F
		v.tmp >>= 32
		v.usedBits -= 32
		return
	}
	v.flushBytes()
}

// flushBytes emits every whole byte the accumulator holds, inserting the
// stuffing bit when the previous byte exceeds 0x8F and the next seven bits are
// all ones.
func (v *vlcWriter) flushBytes() {
	for v.usedBits >= 7 {
		stuffed := v.lastGreaterThan8F && int(v.tmp&0x7F) == 0x7F
		width := 8
		if stuffed {
			width = 7
		}
		if v.usedBits < width {
			v.lastGreaterThan8F = false
			break
		}
		b := byte(v.tmp)
		if stuffed {
			b &= 0x7F
		}
		v.buf = append(v.buf, b)
		v.tmp >>= uint(width)
		v.usedBits -= width
		v.lastGreaterThan8F = b > 0x8F
	}
}

func (v *vlcWriter) bytes() []byte {
	out := make([]byte, 0, len(v.buf))
	for i := len(v.buf) - 1; i >= 1; i-- {
		out = append(out, v.buf[i])
	}
	out = append(out, v.buf[0])
	return out
}

type msWriter struct {
	buf      []byte
	maxBits  int
	usedBits int
	tmp      uint64
}

func newMSWriter() *msWriter {
	m := &msWriter{buf: make([]byte, 0, 2048)}
	m.reset()
	return m
}

// reset returns the writer to the state a fresh one starts in, keeping the
// buffer it already grew.
func (m *msWriter) reset() {
	m.buf = m.buf[:0]
	m.maxBits = 8
	m.usedBits = 0
	m.tmp = 0
}

// encodeQuad writes the four magnitude-sign fields of one quad. Sample i
// contributes uq or uq-1 bits, depending on whether its expected-significance
// bit is clear, and only the samples the significance mask names are written.
//
// The residual magnitude of a sample carries at most eQ bits and the field is
// uq bits wide, so the (1<<width)-1 mask only ever clears one bit: the top
// residual bit of a sample whose missing-MSB flag is set. Clearing that bit
// unconditionally is a no-op for every other sample, which turns the per-sample
// mask into one quad-invariant value. uq is never below one, so no width can be
// negative, and the shift counts are masked so the Go shift guard stays out of
// the loop.
func (m *msWriter) encodeQuad(rho, uq, tuple int, s []uint32) {
	s = s[:4]
	tmp, used, buf := m.tmp, m.usedBits, m.buf
	clears := [2]uint32{0, uint32(1) << (uint(uq-1) & 31)}
	for r := uint(rho); r != 0; r &= r - 1 {
		i := bits.TrailingZeros8(uint8(r))
		bit := (tuple >> i) & 1
		tmp |= uint64(s[i&3]&^clears[bit]) << (uint(used) & 63)
		used += uq - bit
		if used >= 32 {
			// A 0xFF byte changes the capacity of the byte that follows it, so
			// only a span without one can be copied out four bytes at a time.
			word := uint32(tmp)
			if m.maxBits == 8 && (^word-0x01010101)&word&0x80808080 == 0 {
				buf = append(buf, byte(word), byte(word>>8), byte(word>>16), byte(word>>24))
				tmp >>= 32
				used -= 32
			} else {
				m.buf, m.tmp, m.usedBits = buf, tmp, used
				m.flushBytes()
				buf, tmp, used = m.buf, m.tmp, m.usedBits
			}
		}
	}
	m.buf, m.tmp, m.usedBits = buf, tmp, used
}

// flushBytes emits every whole byte the accumulator holds. A byte that follows
// a 0xFF value carries seven bits instead of eight.
func (m *msWriter) flushBytes() {
	for m.usedBits >= m.maxBits {
		b := byte(m.tmp)
		if m.maxBits == 7 {
			b &= 0x7F
		}
		m.buf = append(m.buf, b)
		m.tmp >>= uint(m.maxBits)
		m.usedBits -= m.maxBits
		if b == 0xFF {
			m.maxBits = 7
		} else {
			m.maxBits = 8
		}
	}
}

func (m *msWriter) terminate() {
	m.flushBytes()
	if m.usedBits != 0 {
		t := m.maxBits - m.usedBits
		m.tmp |= uint64((0xFF & ((1 << t) - 1)) << m.usedBits)
		m.usedBits += t
		if byte(m.tmp) != 0xFF {
			m.buf = append(m.buf, byte(m.tmp))
		}
	} else if m.maxBits == 7 && len(m.buf) > 0 {
		m.buf = m.buf[:len(m.buf)-1]
	}
}

type uvlcEntry struct {
	pre, preLen int
	suf, sufLen int
	ext, extLen int
}

func uvlcCode(code int) uvlcEntry {
	switch {
	case code <= 0:
		return uvlcEntry{}
	case code == 1:
		return uvlcEntry{pre: 1, preLen: 1}
	case code == 2:
		return uvlcEntry{pre: 2, preLen: 2}
	case code <= 4:
		return uvlcEntry{pre: 4, preLen: 3, suf: code - 3, sufLen: 1}
	case code <= 32:
		return uvlcEntry{pre: 0, preLen: 3, suf: code - 5, sufLen: 5}
	default:
		return uvlcEntry{
			pre:    0,
			preLen: 3,
			suf:    28 + ((code - 33) % 4),
			sufLen: 5,
			ext:    (code - 33) / 4,
			extLen: 4,
		}
	}
}

func (h *Encoder) encodeCleanup(data []int32) ([]byte, error) {
	if h.kmax <= 0 || h.kmax >= 31 {
		return nil, fmt.Errorf("invalid HTJ2K Kmax: %d", h.kmax)
	}

	// The sign/magnitude words, the three codeword writers and the per-column
	// context arrays are the encoder's own scratch: a block encoder that codes
	// many blocks reuses them instead of allocating a fresh set per block.
	if cap(h.words) < len(data) {
		h.words = make([]uint32, len(data))
	}
	cb := h.words[:len(data)]
	maxVal := fillCodeblockWords(cb, data, h.kmax, h.irreversible)
	h.words = cb
	shift := uint(31 - h.kmax)
	if maxVal < (uint32(1) << shift) {
		return nil, nil
	}

	missingMSBs := h.kmax - 1
	p := uint(30 - missingMSBs)
	if h.mel == nil {
		h.mel = newMELWriter()
		h.vlc = newVLCWriter()
		h.ms = newMSWriter()
	} else {
		h.mel.reset()
		h.vlc.reset()
		h.ms.reset()
	}
	mel, vlc, ms := h.mel, h.vlc, h.ms

	cols := (h.width+1)/2 + 2
	if cap(h.eVal) < cols {
		h.eVal = make([]uint8, cols)
		h.cxVal = make([]uint8, cols)
	}
	eVal := h.eVal[:cols]
	cxVal := h.cxVal[:cols]
	clear(eVal)
	clear(cxVal)

	h.encodeInitialRows(cb, p, mel, vlc, ms, eVal, cxVal)
	h.encodeSubsequentRows(cb, p, mel, vlc, ms, eVal, cxVal)

	melData, vlcData := terminateMELVLC(mel, vlc)
	ms.terminate()

	result := make([]byte, 0, len(ms.buf)+len(melData)+len(vlcData))
	result = append(result, ms.buf...)
	result = append(result, melData...)
	result = append(result, vlcData...)
	if len(melData)+len(vlcData) == 0 {
		return nil, fmt.Errorf("HTJ2K cleanup suffix is empty")
	}
	writeScupLocator(result, len(melData)+len(vlcData))
	return result, nil
}

func codeblockWords(data []int32, kmax int, irreversible bool) ([]uint32, uint32) {
	cb := make([]uint32, len(data))
	return cb, fillCodeblockWords(cb, data, kmax, irreversible)
}

// fillCodeblockWords writes the sign/magnitude words of one code block into dst
// and returns the bitwise OR of their magnitudes.
func fillCodeblockWords(dst []uint32, data []int32, kmax int, irreversible bool) uint32 {
	// The irreversible pass reads coefficients that are already in the 32-bit
	// magnitude domain, so only the reversible one is shifted up. Folding both
	// into one shift of zero keeps a single kernel for the two.
	shift := uint(0)
	if !irreversible {
		shift = uint(31 - kmax)
	}
	var maxVal uint32
	j2ksimd.CodeblockWords(dst[:len(data)], data, shift, &maxVal)
	return maxVal
}

func (h *Encoder) encodeInitialRows(cb []uint32, p uint, mel *melWriter, vlc *vlcWriter, ms *msWriter, eVal, cxVal []uint8) {
	lep := 0
	lcxp := 0
	eVal[lep] = 0
	cxVal[lcxp] = 0
	cq0 := 0

	var scratch [16]uint32
	s := scratch[:8]
	var eQ [8]int32

	for x := 0; x < h.width; x += 4 {
		pair := h.quadPairAt(x, 0)
		rho0, eQMax0, rho1, eQMax1 := 0, 0, 0, 0
		eps0, eps1 := 0, 0
		if pair {
			rho0, rho1, eQMax0, eQMax1, eps0, eps1 = h.prepareQuadPair(cb, p, x, 0, eQ[:], s)
		} else {
			rho0, eQMax0 = h.prepareQuad(cb, p, x, 0, 0, eQ[:], s)
		}
		uq0 := maxInt(eQMax0, 1)
		u0 := uq0 - 1
		// The extractor reports the samples whose exponent equals the quad
		// maximum; the encoder only codes them when the u offset is positive.
		if pair {
			if u0 <= 0 {
				eps0 = 0
			}
		} else {
			eps0 = expectedSignificantBits(eQ[:4], eQMax0, u0)
		}
		eVal[lep] = uint8(maxInt(int(eVal[lep]), int(eQ[1])))
		lep++
		eVal[lep] = uint8(eQ[3])
		cxVal[lcxp] |= uint8((rho0 & 2) >> 1)
		lcxp++
		cxVal[lcxp] = uint8((rho0 & 8) >> 3)

		tuple0 := encodeTuple(true, cq0, rho0, eps0)
		if cq0 == 0 {
			mel.encode(rho0 != 0)
		}
		ms.encodeQuad(rho0, uq0, tuple0, s[:4])

		codeword := uint32(tuple0 >> 8)
		codewordLen := (tuple0 >> 4) & 7
		u1 := 0
		if x+2 < h.width {
			if !pair {
				rho1, eQMax1 = h.prepareQuad(cb, p, x+2, 0, 4, eQ[:], s)
			}
			cq1 := (rho0 >> 1) | (rho0 & 1)
			uq1 := maxInt(eQMax1, 1)
			u1 = uq1 - 1
			if pair {
				if u1 <= 0 {
					eps1 = 0
				}
			} else {
				eps1 = expectedSignificantBits(eQ[4:8], eQMax1, u1)
			}
			eVal[lep] = uint8(maxInt(int(eVal[lep]), int(eQ[5])))
			lep++
			eVal[lep] = uint8(eQ[7])
			cxVal[lcxp] |= uint8((rho1 & 2) >> 1)
			lcxp++
			cxVal[lcxp] = uint8((rho1 & 8) >> 3)

			tuple1 := encodeTuple(true, cq1, rho1, eps1)
			codeword |= uint32(tuple1>>8) << uint(codewordLen)
			codewordLen += (tuple1 >> 4) & 7
			if cq1 == 0 {
				mel.encode(rho1 != 0)
			}
			ms.encodeQuad(rho1, uq1, tuple1, s[4:8])
		}

		if u0 > 0 && u1 > 0 {
			mel.encode(minInt(u0, u1) > 2)
		}
		uvlc, uvlcLen := uvlcPair(true, u0, u1)
		vlc.encode(codeword|uvlc<<uint(codewordLen), codewordLen+uvlcLen)
		cq0 = (rho1 >> 1) | (rho1 & 1)
	}
	eVal[lep+1] = 0
}

func (h *Encoder) encodeSubsequentRows(cb []uint32, p uint, mel *melWriter, vlc *vlcWriter, ms *msWriter, eVal, cxVal []uint8) {
	var scratch [16]uint32
	s := scratch[:8]
	var eQ [8]int32

	for y := 2; y < h.height; y += 2 {
		lep := 0
		maxE := maxInt(int(eVal[lep]), int(eVal[lep+1])) - 1
		eVal[lep] = 0
		lcxp := 0
		cq0 := int(cxVal[lcxp]) + (int(cxVal[lcxp+1]) << 2)
		cxVal[lcxp] = 0

		for x := 0; x < h.width; x += 4 {
			pair := h.quadPairAt(x, y)
			rho0, eQMax0, rho1, eQMax1 := 0, 0, 0, 0
			eps0, eps1 := 0, 0
			if pair {
				rho0, rho1, eQMax0, eQMax1, eps0, eps1 = h.prepareQuadPair(cb, p, x, y, eQ[:], s)
			} else {
				rho0, eQMax0 = h.prepareQuad(cb, p, x, y, 0, eQ[:], s)
			}
			kappa := 1
			if rho0&(rho0-1) != 0 {
				kappa = maxInt(1, maxE)
			}
			uq0 := maxInt(eQMax0, kappa)
			u0 := uq0 - kappa
			if pair {
				if u0 <= 0 {
					eps0 = 0
				}
			} else {
				eps0 = expectedSignificantBits(eQ[:4], eQMax0, u0)
			}
			eVal[lep] = uint8(maxInt(int(eVal[lep]), int(eQ[1])))
			lep++
			maxE = maxInt(int(eVal[lep]), int(eVal[lep+1])) - 1
			eVal[lep] = uint8(eQ[3])
			cxVal[lcxp] |= uint8((rho0 & 2) >> 1)
			lcxp++
			cq1 := int(cxVal[lcxp]) + (int(cxVal[lcxp+1]) << 2)
			cxVal[lcxp] = uint8((rho0 & 8) >> 3)

			tuple0 := encodeTuple(false, cq0, rho0, eps0)
			if cq0 == 0 {
				mel.encode(rho0 != 0)
			}
			ms.encodeQuad(rho0, uq0, tuple0, s[:4])

			codeword := uint32(tuple0 >> 8)
			codewordLen := (tuple0 >> 4) & 7
			u1 := 0
			if x+2 < h.width {
				if !pair {
					rho1, eQMax1 = h.prepareQuad(cb, p, x+2, y, 4, eQ[:], s)
				}
				kappa = 1
				if rho1&(rho1-1) != 0 {
					kappa = maxInt(1, maxE)
				}
				cq1 |= ((rho0 & 4) >> 1) | ((rho0 & 8) >> 2)
				uq1 := maxInt(eQMax1, kappa)
				u1 = uq1 - kappa
				if pair {
					if u1 <= 0 {
						eps1 = 0
					}
				} else {
					eps1 = expectedSignificantBits(eQ[4:8], eQMax1, u1)
				}
				eVal[lep] = uint8(maxInt(int(eVal[lep]), int(eQ[5])))
				lep++
				maxE = maxInt(int(eVal[lep]), int(eVal[lep+1])) - 1
				eVal[lep] = uint8(eQ[7])
				cxVal[lcxp] |= uint8((rho1 & 2) >> 1)
				lcxp++
				cq0 = int(cxVal[lcxp]) + (int(cxVal[lcxp+1]) << 2)
				cxVal[lcxp] = uint8((rho1 & 8) >> 3)

				tuple1 := encodeTuple(false, cq1, rho1, eps1)
				codeword |= uint32(tuple1>>8) << uint(codewordLen)
				codewordLen += (tuple1 >> 4) & 7
				if cq1 == 0 {
					mel.encode(rho1 != 0)
				}
				ms.encodeQuad(rho1, uq1, tuple1, s[4:8])
			}

			uvlc, uvlcLen := uvlcPair(false, u0, u1)
			vlc.encode(codeword|uvlc<<uint(codewordLen), codewordLen+uvlcLen)
			cq0 |= ((rho1 & 4) >> 1) | ((rho1 & 8) >> 2)
		}
	}
}

// prepareOJPHQuad prepares the four samples of one quad in a single loop. The
// per-sample helper this replaces was called four times per quad and never
// inlined, so the pointer exchanges dominated the work.
func (h *Encoder) prepareQuad(cb []uint32, p uint, x, y, offset int, eQ []int32, s []uint32) (rho, eQMax int) {
	w := h.width
	height := h.height
	// A quad that is not against the right or bottom edge needs no per-sample
	// bound test, which is the common case: load the four samples up front.
	var ts [4]uint32
	var inside [4]bool
	if x+1 < w && y+1 < height {
		base := y*w + x
		below := base + w
		// Sample i sits at (x+i>>1, y+i&1), so the pair order is column major.
		ts[0], ts[1], ts[2], ts[3] = cb[base], cb[below], cb[base+1], cb[below+1]
		inside[0], inside[1], inside[2], inside[3] = true, true, true, true
	} else {
		for i := 0; i < 4; i++ {
			sx := x + (i >> 1)
			sy := y + (i & 1)
			if sx >= w || sy >= height {
				continue
			}
			ts[i] = cb[sy*w+sx]
			inside[i] = true
		}
	}
	for i := 0; i < 4; i++ {
		if !inside[i] {
			eQ[offset+i] = 0
			continue
		}
		t := ts[i]
		val := (t + t) >> p
		val &= ^uint32(1)
		if val == 0 {
			eQ[offset+i] = 0
			continue
		}
		rho |= 1 << uint(i)
		val--
		e := bits.Len32(val)
		eQ[offset+i] = int32(e)
		if e > eQMax {
			eQMax = e
		}
		val--
		s[offset+i] = val + (t >> 31)
	}
	return rho, eQMax
}

// quadPairAt reports whether the two quads starting at column x of row y are an
// interior pair the vector extractor can handle: four columns and both rows
// must exist, and the CPU must have AVX2. Edge pairs keep the scalar path,
// which carries the per-sample bound tests.
func (h *Encoder) quadPairAt(x, y int) bool {
	return useQuadPair && quadPairAvailable && x+3 < h.width && y+1 < h.height
}

// prepareQuadPair runs the vector extractor for the two quads at (x, y). Its
// result packs both significance masks, both exponent maxima and the two
// expected-significance masks; the exponents and residual magnitudes land in eQ
// and s. The returned masks still need the caller's u offset gating.
func (h *Encoder) prepareQuadPair(cb []uint32, p uint, x, y int, eQ []int32, s []uint32) (rho0, rho1, eQMax0, eQMax1, eps0, eps1 int) {
	base := y*h.width + x
	packed := j2ksimd.PrepareQuadPair(cb, base, base+h.width, int(p), eQ[:8], s[:8])
	return int(packed & 0xF), int(packed>>4) & 0xF,
		int(packed>>8) & 0xFF, int(packed>>16) & 0xFF,
		int(packed>>24) & 0xF, int(packed>>28) & 0xF
}

func expectedSignificantBits(eQ []int32, eQMax int, u int) int {
	if u <= 0 {
		return 0
	}
	eps := 0
	for i, v := range eQ {
		if int(v) == eQMax {
			eps |= 1 << uint(i)
		}
	}
	return eps
}

func encodeTuple(initial bool, cq, rho, eps int) int {
	if rho == 0 && cq == 0 {
		return 0
	}
	if initial {
		entry := encoderVLCTable0[(cq<<8)|(rho<<4)|eps]
		return int(entry)
	}
	entry := encoderVLCTable1[(cq<<8)|(rho<<4)|eps]
	return int(entry)
}

var encoderVLCTable0 [2048]uint16
var encoderVLCTable1 [2048]uint16

// uvlcPairsInitial and uvlcPairsLater hold the UVLC bits of one row pair as
// word | length<<16, indexed by u0 | u1<<5. Folding the two codes of a pair
// into one word lets a row pair reach the VLC writer in a single call.
var uvlcPairsInitial [1024]uint32
var uvlcPairsLater [1024]uint32

func init() {
	initEncoderVLCTable(VLCTbl0, &encoderVLCTable0)
	initEncoderVLCTable(VLCTbl1, &encoderVLCTable1)
	initUVLCPairTables()
}

func initUVLCPairTables() {
	for u0 := 0; u0 < 32; u0++ {
		for u1 := 0; u1 < 32; u1++ {
			uvlcPairsInitial[u0|u1<<5] = packUVLCPair(true, u0, u1)
			uvlcPairsLater[u0|u1<<5] = packUVLCPair(false, u0, u1)
		}
	}
}

// uvlcPair returns the UVLC bits of a row pair and their count. Both offsets
// stay below 32 for every code block the cleanup pass can produce, so the
// table covers the paths that occur; the packing routine is the fallback.
func uvlcPair(initial bool, u0, u1 int) (uint32, int) {
	if uint(u0) < 32 && uint(u1) < 32 {
		packed := uvlcPairsLater[u0|u1<<5]
		if initial {
			packed = uvlcPairsInitial[u0|u1<<5]
		}
		return packed & 0xFFFF, int(packed >> 16)
	}
	packed := packUVLCPair(initial, u0, u1)
	return packed & 0xFFFF, int(packed >> 16)
}

func packUVLCPair(initial bool, u0, u1 int) uint32 {
	var c0, c1 uvlcEntry
	switch {
	case initial && u0 > 2 && u1 > 2:
		c0, c1 = uvlcCode(u0-2), uvlcCode(u1-2)
	case initial && u0 > 2 && u1 > 0:
		c0 = uvlcCode(u0)
		l := c0.preLen
		word := c0.pre | (u1-1)<<uint(l)
		l++
		word |= c0.suf << uint(l)
		l += c0.sufLen
		return uint32(word) | uint32(l)<<16
	default:
		c0, c1 = uvlcCode(u0), uvlcCode(u1)
	}
	l := c0.preLen + c1.preLen
	word := c0.pre | c1.pre<<uint(c0.preLen)
	word |= c0.suf << uint(l)
	l += c0.sufLen
	word |= c1.suf << uint(l)
	l += c1.sufLen
	return uint32(word) | uint32(l)<<16
}

func initEncoderVLCTable(src []VLCEntry, dst *[2048]uint16) {
	var best *VLCEntry
	for i := 0; i < 2048; i++ {
		cq := i >> 8
		rho := (i >> 4) & 0xF
		eps := i & 0xF
		if (eps&rho) != eps || (rho == 0 && cq == 0) {
			dst[i] = 0
			continue
		}
		best = nil
		if eps != 0 {
			bestEK := -1
			for j := range src {
				entry := &src[j]
				if int(entry.CQ) == cq && int(entry.Rho) == rho && entry.UOff == 1 && (eps&int(entry.EK)) == int(entry.E1) {
					ones := bits.OnesCount8(entry.EK)
					if ones >= bestEK {
						best = entry
						bestEK = ones
					}
				}
			}
		} else {
			for j := range src {
				entry := &src[j]
				if int(entry.CQ) == cq && int(entry.Rho) == rho && entry.UOff == 0 {
					best = entry
					break
				}
			}
		}
		if best != nil {
			dst[i] = uint16(best.Cwd)<<8 | uint16(best.CwdLen)<<4 | uint16(best.EK)
		}
	}
}

func terminateMELVLC(mel *melWriter, vlc *vlcWriter) ([]byte, []byte) {
	vlc.flushBytes()
	if mel.run > 0 {
		mel.emitBit(1)
	}
	mel.tmp <<= mel.remainingBits
	melMask := uint64((0xFF << mel.remainingBits) & 0xFF)
	vlcMask := uint64(0)
	if vlc.usedBits > 0 {
		vlcMask = uint64(0xFF >> (8 - vlc.usedBits))
	}
	if (melMask | vlcMask) == 0 {
		return mel.buf, vlc.bytes()
	}
	melTmp := uint64(mel.tmp)
	fuse := melTmp | vlc.tmp
	if (((fuse^melTmp)&melMask)|((fuse^vlc.tmp)&vlcMask)) == 0 && fuse != 0xFF && len(vlc.buf) > 1 {
		mel.buf = append(mel.buf, byte(fuse))
	} else {
		mel.buf = append(mel.buf, byte(melTmp))
		vlc.buf = append(vlc.buf, byte(vlc.tmp))
	}
	return mel.buf, vlc.bytes()
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
