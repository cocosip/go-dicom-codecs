package block

import (
	"fmt"
	"math/bits"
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
	tmp               int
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

func (v *vlcWriter) encode(cwd, cwdLen int) {
	for cwdLen > 0 {
		availBits := 8
		if v.lastGreaterThan8F {
			availBits--
		}
		availBits -= v.usedBits

		t := minInt(availBits, cwdLen)
		v.tmp |= (cwd & ((1 << t) - 1)) << v.usedBits
		v.usedBits += t
		availBits -= t
		cwdLen -= t
		cwd >>= t

		if availBits == 0 {
			if v.lastGreaterThan8F && v.tmp != 0x7F {
				v.lastGreaterThan8F = false
				continue
			}
			v.buf = append(v.buf, byte(v.tmp))
			v.lastGreaterThan8F = v.tmp > 0x8F
			v.tmp = 0
			v.usedBits = 0
		}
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
	tmp      uint32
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

func (m *msWriter) encode(cwd uint32, cwdLen int) {
	for cwdLen > 0 {
		t := minInt(m.maxBits-m.usedBits, cwdLen)
		m.tmp |= (cwd & ((1 << t) - 1)) << m.usedBits
		m.usedBits += t
		cwd >>= t
		cwdLen -= t
		if m.usedBits >= m.maxBits {
			b := byte(m.tmp)
			m.buf = append(m.buf, b)
			if b == 0xFF {
				m.maxBits = 7
			} else {
				m.maxBits = 8
			}
			m.tmp = 0
			m.usedBits = 0
		}
	}
}

func (m *msWriter) terminate() {
	if m.usedBits != 0 {
		t := m.maxBits - m.usedBits
		m.tmp |= uint32((0xFF & ((1 << t) - 1)) << m.usedBits)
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
	cb := dst
	shift := uint(31 - kmax)
	var maxVal uint32
	for i, v := range data {
		sign := uint32(0)
		mag := v
		if mag < 0 {
			sign = 0x80000000
			mag = -mag
		}
		val := uint32(mag)
		if !irreversible {
			val <<= shift
		}
		cb[i] = sign | val
		maxVal |= val
	}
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
	var eQ [8]int

	for x := 0; x < h.width; x += 4 {
		rho0, eQMax0 := h.prepareQuad(cb, p, x, 0, 0, eQ[:], s)
		uq0 := maxInt(eQMax0, 1)
		u0 := uq0 - 1
		eps0 := expectedSignificantBits(eQ[:4], eQMax0, u0)
		eVal[lep] = uint8(maxInt(int(eVal[lep]), eQ[1]))
		lep++
		eVal[lep] = uint8(eQ[3])
		cxVal[lcxp] |= uint8((rho0 & 2) >> 1)
		lcxp++
		cxVal[lcxp] = uint8((rho0 & 8) >> 3)

		tuple0 := encodeTuple(true, cq0, rho0, eps0)
		vlc.encode(tuple0>>8, (tuple0>>4)&7)
		if cq0 == 0 {
			mel.encode(rho0 != 0)
		}
		encodeMagSgn(ms, rho0, uq0, tuple0, s[:4])

		u1 := 0
		rho1, eQMax1 := 0, 0
		if x+2 < h.width {
			rho1, eQMax1 = h.prepareQuad(cb, p, x+2, 0, 4, eQ[:], s)
			cq1 := (rho0 >> 1) | (rho0 & 1)
			uq1 := maxInt(eQMax1, 1)
			u1 = uq1 - 1
			eps1 := expectedSignificantBits(eQ[4:8], eQMax1, u1)
			eVal[lep] = uint8(maxInt(int(eVal[lep]), eQ[5]))
			lep++
			eVal[lep] = uint8(eQ[7])
			cxVal[lcxp] |= uint8((rho1 & 2) >> 1)
			lcxp++
			cxVal[lcxp] = uint8((rho1 & 8) >> 3)

			tuple1 := encodeTuple(true, cq1, rho1, eps1)
			vlc.encode(tuple1>>8, (tuple1>>4)&7)
			if cq1 == 0 {
				mel.encode(rho1 != 0)
			}
			encodeMagSgn(ms, rho1, uq1, tuple1, s[4:8])
		}

		if u0 > 0 && u1 > 0 {
			mel.encode(minInt(u0, u1) > 2)
		}
		encodeInitialUVLC(vlc, u0, u1)
		cq0 = (rho1 >> 1) | (rho1 & 1)
	}
	eVal[lep+1] = 0
}

func (h *Encoder) encodeSubsequentRows(cb []uint32, p uint, mel *melWriter, vlc *vlcWriter, ms *msWriter, eVal, cxVal []uint8) {
	var scratch [16]uint32
	s := scratch[:8]
	var eQ [8]int

	for y := 2; y < h.height; y += 2 {
		lep := 0
		maxE := maxInt(int(eVal[lep]), int(eVal[lep+1])) - 1
		eVal[lep] = 0
		lcxp := 0
		cq0 := int(cxVal[lcxp]) + (int(cxVal[lcxp+1]) << 2)
		cxVal[lcxp] = 0

		for x := 0; x < h.width; x += 4 {
			rho0, eQMax0 := h.prepareQuad(cb, p, x, y, 0, eQ[:], s)
			kappa := 1
			if rho0&(rho0-1) != 0 {
				kappa = maxInt(1, maxE)
			}
			uq0 := maxInt(eQMax0, kappa)
			u0 := uq0 - kappa
			eps0 := expectedSignificantBits(eQ[:4], eQMax0, u0)
			eVal[lep] = uint8(maxInt(int(eVal[lep]), eQ[1]))
			lep++
			maxE = maxInt(int(eVal[lep]), int(eVal[lep+1])) - 1
			eVal[lep] = uint8(eQ[3])
			cxVal[lcxp] |= uint8((rho0 & 2) >> 1)
			lcxp++
			cq1 := int(cxVal[lcxp]) + (int(cxVal[lcxp+1]) << 2)
			cxVal[lcxp] = uint8((rho0 & 8) >> 3)

			tuple0 := encodeTuple(false, cq0, rho0, eps0)
			vlc.encode(tuple0>>8, (tuple0>>4)&7)
			if cq0 == 0 {
				mel.encode(rho0 != 0)
			}
			encodeMagSgn(ms, rho0, uq0, tuple0, s[:4])

			u1 := 0
			rho1, eQMax1 := 0, 0
			if x+2 < h.width {
				rho1, eQMax1 = h.prepareQuad(cb, p, x+2, y, 4, eQ[:], s)
				kappa = 1
				if rho1&(rho1-1) != 0 {
					kappa = maxInt(1, maxE)
				}
				cq1 |= ((rho0 & 4) >> 1) | ((rho0 & 8) >> 2)
				uq1 := maxInt(eQMax1, kappa)
				u1 = uq1 - kappa
				eps1 := expectedSignificantBits(eQ[4:8], eQMax1, u1)
				eVal[lep] = uint8(maxInt(int(eVal[lep]), eQ[5]))
				lep++
				maxE = maxInt(int(eVal[lep]), int(eVal[lep+1])) - 1
				eVal[lep] = uint8(eQ[7])
				cxVal[lcxp] |= uint8((rho1 & 2) >> 1)
				lcxp++
				cq0 = int(cxVal[lcxp]) + (int(cxVal[lcxp+1]) << 2)
				cxVal[lcxp] = uint8((rho1 & 8) >> 3)

				tuple1 := encodeTuple(false, cq1, rho1, eps1)
				vlc.encode(tuple1>>8, (tuple1>>4)&7)
				if cq1 == 0 {
					mel.encode(rho1 != 0)
				}
				encodeMagSgn(ms, rho1, uq1, tuple1, s[4:8])
			}

			encodeNonInitialUVLC(vlc, u0, u1)
			cq0 |= ((rho1 & 4) >> 1) | ((rho1 & 8) >> 2)
		}
	}
}

// prepareOJPHQuad prepares the four samples of one quad in a single loop. The
// per-sample helper this replaces was called four times per quad and never
// inlined, so the pointer exchanges dominated the work.
func (h *Encoder) prepareQuad(cb []uint32, p uint, x, y, offset int, eQ []int, s []uint32) (rho, eQMax int) {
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
		eQ[offset+i] = e
		if e > eQMax {
			eQMax = e
		}
		val--
		s[offset+i] = val + (t >> 31)
	}
	return rho, eQMax
}

func expectedSignificantBits(eQ []int, eQMax int, u int) int {
	if u <= 0 {
		return 0
	}
	eps := 0
	for i, v := range eQ {
		if v == eQMax {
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

func init() {
	initEncoderVLCTable(VLCTbl0, &encoderVLCTable0)
	initEncoderVLCTable(VLCTbl1, &encoderVLCTable1)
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

func encodeMagSgn(ms *msWriter, rho, uq, tuple int, s []uint32) {
	for i := 0; i < 4; i++ {
		if rho&(1<<uint(i)) == 0 {
			continue
		}
		m := uq - ((tuple >> uint(i)) & 1)
		if m < 0 {
			m = 0
		}
		ms.encode(s[i]&((1<<uint(m))-1), m)
	}
}

func encodeInitialUVLC(vlc *vlcWriter, u0, u1 int) {
	if u0 > 2 && u1 > 2 {
		c0 := uvlcCode(u0 - 2)
		c1 := uvlcCode(u1 - 2)
		vlc.encode(c0.pre, c0.preLen)
		vlc.encode(c1.pre, c1.preLen)
		vlc.encode(c0.suf, c0.sufLen)
		vlc.encode(c1.suf, c1.sufLen)
		return
	}
	if u0 > 2 && u1 > 0 {
		c0 := uvlcCode(u0)
		vlc.encode(c0.pre, c0.preLen)
		vlc.encode(u1-1, 1)
		vlc.encode(c0.suf, c0.sufLen)
		return
	}
	c0 := uvlcCode(u0)
	c1 := uvlcCode(u1)
	vlc.encode(c0.pre, c0.preLen)
	vlc.encode(c1.pre, c1.preLen)
	vlc.encode(c0.suf, c0.sufLen)
	vlc.encode(c1.suf, c1.sufLen)
}

func encodeNonInitialUVLC(vlc *vlcWriter, u0, u1 int) {
	c0 := uvlcCode(u0)
	c1 := uvlcCode(u1)
	vlc.encode(c0.pre, c0.preLen)
	vlc.encode(c1.pre, c1.preLen)
	vlc.encode(c0.suf, c0.sufLen)
	vlc.encode(c1.suf, c1.sufLen)
}

func terminateMELVLC(mel *melWriter, vlc *vlcWriter) ([]byte, []byte) {
	if mel.run > 0 {
		mel.emitBit(1)
	}
	mel.tmp <<= mel.remainingBits
	melMask := (0xFF << mel.remainingBits) & 0xFF
	vlcMask := 0
	if vlc.usedBits > 0 {
		vlcMask = 0xFF >> (8 - vlc.usedBits)
	}
	if (melMask | vlcMask) == 0 {
		return mel.buf, vlc.bytes()
	}
	fuse := mel.tmp | vlc.tmp
	if (((fuse^mel.tmp)&melMask)|((fuse^vlc.tmp)&vlcMask)) == 0 && fuse != 0xFF && len(vlc.buf) > 1 {
		mel.buf = append(mel.buf, byte(fuse))
	} else {
		mel.buf = append(mel.buf, byte(mel.tmp))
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
