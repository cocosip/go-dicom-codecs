package block

import (
	"encoding/binary"
	"math/bits"
)

// Reverse VLC decoding for HTJ2K VLC segments that grow backward.
// Matches the HT engine's rev_init/rev_fetch/rev_advance implementation:
// - Scup is packed into the last 12 bits of the cleanup suffix
// - VLC reading starts from the upper nibble of the penultimate byte
// - Bytes are read from end to start and consumed LSB-first from tmp

type reverseBitReader struct {
	data     []byte
	pos      int
	tmp      uint64
	num      int // number of valid bits in tmp
	unstuff  bool
	initDone bool
}

func (r *reverseBitReader) init() bool {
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

func (r *reverseBitReader) readChunk() {
	if r.num > 32 {
		return
	}
	var val uint32
	if r.pos >= 3 {
		val = binary.LittleEndian.Uint32(r.data[r.pos-3 : r.pos+1])
		r.pos -= 4
		// A stuffed bit is only removed from a byte whose low seven bits are
		// all ones, so a chunk without such a byte contributes all 32 bits.
		x := ^val & 0x7F7F7F7F
		if (x-0x01010101)&^x&0x80808080 == 0 {
			r.tmp |= uint64(bits.ReverseBytes32(val)) << uint(r.num)
			r.num += 32
			r.unstuff = (val & 0xFF) > 0x8F
			return
		}
	} else {
		shift := 24
		for i := 0; i < 4 && r.pos >= 0; i++ {
			val |= uint32(r.data[r.pos]) << uint(shift)
			r.pos--
			shift -= 8
		}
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

// fetch returns the next 32 code word bits, refilling at most as needed. One
// fetch serves a whole quad pair: the two code words, the U-VLC prefix and its
// suffix consume at most 29 bits.
func (r *reverseBitReader) fetch() uint32 {
	if !r.initDone {
		r.init()
	}
	for r.num < 32 && r.pos >= 0 {
		r.readChunk()
	}
	return uint32(r.tmp)
}

// advance consumes n bits and returns the following window, so a caller reads
// a codeword and the next one without leaving the register.
func (r *reverseBitReader) advance(n uint32) uint32 {
	if int(n) > r.num {
		r.tmp = 0
		r.num = 0
		return 0
	}
	r.tmp >>= n
	r.num -= int(n)
	return uint32(r.tmp)
}

func (r *reverseBitReader) readMore(minBits int) bool {
	if !r.init() {
		return false
	}
	for r.num < minBits {
		if r.pos < 0 {
			break
		}
		r.readChunk()
	}
	return r.num >= minBits
}

func (r *reverseBitReader) readBits(n int) (uint32, bool) {
	if n == 0 {
		return 0, true
	}
	if !r.readMore(n) {
		return 0, false
	}
	mask := uint64((1 << uint(n)) - 1)
	val := uint32(r.tmp & mask)
	r.tmp >>= uint(n)
	r.num -= n
	return val, true
}

func (r *reverseBitReader) ReadBit() (uint8, error) {
	bit, ok := r.readBits(1)
	if !ok {
		return 0, ErrInsufficientData
	}
	return uint8(bit), nil
}

func (r *reverseBitReader) ReadBitsLE(n int) (uint32, error) {
	val, ok := r.readBits(n)
	if !ok {
		return 0, ErrInsufficientData
	}
	return val, nil
}

// NewVLCReverseDecoder creates a reverse VLC decoder for standard HTJ2K cleanup suffixes.
func NewVLCReverseDecoder(data []byte) VLCQuadDecoder {
	decoder := NewVLCDecoder(data)
	decoder.reader = &reverseBitReader{data: data}
	return decoder
}
