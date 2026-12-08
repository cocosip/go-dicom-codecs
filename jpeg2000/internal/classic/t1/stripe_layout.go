package t1

import "math/bits"

// The decoder keeps one 64-bit flag word per stripe column. Three bits per row
// carry the west neighbour, the sample itself, and the east neighbour, and a
// virtual row above and below completes every sample's 3x3 neighbourhood in
// nine contiguous bits. A pass therefore reads the zero-coding pattern with one
// shift, tests a whole column with one word, and visits only the rows a
// significance mask selects instead of testing all four.
//
// The sign of a significant sample lives at the same offset 32 bits higher, so
// the cardinal signs of a neighbourhood come from the same shift.

const (
	// colSig selects the sample bit of each of the four rows.
	colSig = uint32(0b10010010010000)
	// colVis selects the visited bit of each row, 14 bits higher.
	colVis = colSig << 14
	// colNeighborMask selects the eight neighbours inside a nine-bit window that
	// starts four bits below the sample.
	colNeighborMask = uint32(0x1EF)

	// ctxSignBase and ctxMagBase are the first MQ context of each context
	// group, matching ISO/IEC 15444-1 Table D.1.
	ctxSignBase = 9
	ctxMagBase  = 14
)

// decDataStrideOf is the coefficient count of one padded stripe, with the guard
// column on each side.
func decDataStrideOf(width int) int { return (width + 2) << 2 }

// decDataSizeOf is the coefficient count of the padded stripe layout, which
// carries a guard stripe above and below the block.
func decDataSizeOf(width, height int) int {
	return (stripeCountOf(height) + 2) * decDataStrideOf(width)
}

// decFlagSizeOf is the flag word count, one word per padded column and stripe.
func decFlagSizeOf(width, height int) int {
	return (width + 2) * (stripeCountOf(height) + 2)
}

// decColumnBase is the coefficient index of the first row of a column.
func decColumnBase(width, stripe, x int) int {
	return ((stripe+1)*(width+2) + x + 1) << 2
}

// stripeCardinal collects the four cardinal neighbour bits of one row from a
// nine-bit window, as north, south, west, east.
func stripeCardinal(window uint32) uint32 {
	return ((window >> 1) & 1) | ((window >> 6) & 2) | ((window >> 1) & 4) | ((window >> 2) & 8)
}

// markStripeSignificant records a newly significant sample in the flag words of
// its neighbours: the sample bit moves into the west, east, north, and south
// positions of the columns around it, and the sign travels along with the
// cardinal ones so a later sign context reads it without touching the data.
func markStripeSignificant(flags []uint64, flagStride, index, row int, mask uint64) {
	shift := uint(3*row) & 31
	flags[index] |= mask << (4 + shift)
	flags[index-1] |= mask << (5 + shift)
	flags[index+1] |= mask << (3 + shift)
	if row == 0 {
		north := index - flagStride
		flags[north-1] |= 1 << 17
		flags[north] |= mask << 16
		flags[north+1] |= 1 << 15
	}
	if row == 3 {
		south := index + flagStride
		flags[south-1] |= 4
		flags[south] |= mask << 1
		flags[south+1] |= 1
	}
}

// signContextEntry is the sign context of a neighbourhood together with the
// prediction the decoder XORs into the decoded sign bit.
type signContextEntry struct {
	ctx  uint8
	pred bool
}

var (
	// stripeZeroContexts maps a nine-bit neighbourhood to its zero-coding context.
	stripeZeroContexts [4][512]uint8
	// stripeSignContexts maps a neighbourhood's significant cardinal directions and
	// their signs to a sign context and prediction.
	stripeSignContexts [256]signContextEntry
)

func init() {
	for orientation := 0; orientation < 4; orientation++ {
		for pattern := 0; pattern < 512; pattern++ {
			stripeZeroContexts[orientation][pattern] = zeroCodingContextOf(uint32(pattern), orientation)
		}
	}
	for index := 0; index < 256; index++ {
		significance := uint32(index) & 0xF
		signs := uint32(index) >> 4
		ctx, pred := signCodingContextOf(significance, signs&significance)
		stripeSignContexts[index] = signContextEntry{ctx: uint8(ctxSignBase) + ctx, pred: pred}
	}
}

// zeroCodingContextOf returns the zero-coding context of a nine-bit
// neighbourhood window.
func zeroCodingContextOf(pattern uint32, orientation int) uint8 {
	horizontal := bits.OnesCount32(pattern & ((1 << 3) | (1 << 5)))
	vertical := bits.OnesCount32(pattern & ((1 << 1) | (1 << 7)))
	diagonal := bits.OnesCount32(pattern & ((1 << 0) | (1 << 2) | (1 << 6) | (1 << 8)))
	if orientation == 1 {
		horizontal, vertical = vertical, horizontal
	}
	if orientation == 3 {
		switch diagonal {
		case 0:
			switch horizontal + vertical {
			case 0:
				return 0
			case 1:
				return 1
			default:
				return 2
			}
		case 1:
			switch horizontal + vertical {
			case 0:
				return 3
			case 1:
				return 4
			default:
				return 5
			}
		case 2:
			if horizontal+vertical == 0 {
				return 6
			}
			return 7
		default:
			return 8
		}
	}
	switch horizontal {
	case 0:
		switch vertical {
		case 0:
			switch diagonal {
			case 0:
				return 0
			case 1:
				return 1
			default:
				return 2
			}
		case 1:
			return 3
		default:
			return 4
		}
	case 1:
		if vertical == 0 {
			if diagonal == 0 {
				return 5
			}
			return 6
		}
		return 7
	default:
		return 8
	}
}

// signCodingContextOf returns the sign context offset and its prediction from
// the significant cardinal directions and which of them are negative.
func signCodingContextOf(significance, negative uint32) (uint8, bool) {
	positive := significance &^ negative
	horizontal := boolInt(positive&0xC != 0) - boolInt(negative&0xC != 0)
	vertical := boolInt(positive&0x3 != 0) - boolInt(negative&0x3 != 0)
	prediction := horizontal < 0 || (horizontal == 0 && vertical < 0)
	if horizontal < 0 {
		horizontal, vertical = -horizontal, -vertical
	}
	switch {
	case horizontal == 0:
		if vertical == 0 {
			return 0, prediction
		}
		return 1, prediction
	case vertical < 0:
		return 2, prediction
	case vertical == 0:
		return 3, prediction
	default:
		return 4, prediction
	}
}

func boolInt(value bool) int {
	if value {
		return 1
	}
	return 0
}

// setSignificant decodes the sign of a sample that just became significant,
// stores the reconstructed coefficient, and marks its neighbours.
func (t1 *Decoder) setSignificant(fi, column, stripe, row int, raw bool) {
	mqc := t1.mqc
	var sign int
	if raw {
		sign = mqc.RawDecode()
	} else {
		word := t1.flags[fi]
		// row is 0..3, so the shift is one of 0, 3, 6, 9.
		shift := uint(3*row) & 15
		significance := stripeCardinal(uint32(word) >> shift)
		signs := stripeCardinal(uint32(word >> (32 + shift)))
		entry := stripeSignContexts[significance|signs<<4]
		sign = mqc.TryDecode(int(entry.ctx))
		if sign < 0 {
			sign = mqc.Decode(int(entry.ctx))
		}
		if entry.pred {
			sign ^= 1
		}
	}
	mask := uint64(1)
	if sign != 0 {
		mask |= 1 << 32
	}
	// A newly significant sample reconstructs at the bit-plane's center (reference
	// rule) or at the bit-plane itself, so the mode is read once per sample
	// rather than through a per-sample helper call.
	value := int32(1) << (uint(t1.bitplane) & 31)
	if t1.reconstruction {
		value |= value >> 1
	}
	if sign != 0 {
		value = -value
	}
	t1.data[decColumnBase(t1.width, stripe, column)+row] = value
	markStripeSignificant(t1.flags, t1.width+2, fi, row, mask)
}
