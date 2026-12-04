package t1

// The block layout follows the reference coders. `data` keeps the four rows of
// a column adjacent so a stripe's column is one contiguous run of samples, and
// `flags` keeps one 64-bit word per column and stripe, carrying the sixteen
// flag bits of each row in its own field. A pass tests a whole column with one
// load and touches a quarter of the memory it would with a word per
// coefficient, which is what the line profile of the three passes asked for.

const (
	// flagFieldBits is the width of one row's flag bits inside a column word.
	flagFieldBits = 16
	// flagFieldMask32 and flagFieldMask64 select one row's field.
	flagFieldMask32 = uint32(0xFFFF)
	flagFieldMask64 = uint64(0xFFFF)
	// The same single flag bit in all four row fields, so a pass can compare a
	// whole column against it with one instruction.
	flagSigAll      = uint64(T1Sig) * 0x0001000100010001
	flagVisitAll    = uint64(T1Visit) * 0x0001000100010001
	flagSigNbrAll   = uint64(T1SigNeighbors) * 0x0001000100010001
	flagVisitOrSig  = flagVisitAll | flagSigAll
)

// stripeCountOf is the number of four-row stripes a block of this height
// covers, with the last stripe padded out to four rows.
func stripeCountOf(height int) int {
	return (height + 3) >> 2
}

// dataStrideOf is the number of coefficients in one stripe of the block.
func dataStrideOf(width int) int {
	return width << 2
}

// dataSizeOf is the coefficient count the padded stripe layout needs.
func dataSizeOf(width, height int) int {
	return stripeCountOf(height) * dataStrideOf(width)
}

// flagSizeOf is the flag word count, which carries one stripe of padding above
// and below the block so neighbour updates need no bounds checks.
func flagSizeOf(width, height int) int {
	return (width + 2) * (stripeCountOf(height) + 2)
}

// clearVisitField drops the visit bit of every row of every column word.
func clearVisitField(flags []uint64) {
	mask := ^(uint64(T1Visit) * 0x0001000100010001)
	for i := range flags {
		flags[i] &= mask
	}
}

// setFlagField writes one row's flag bits into a column word.
func setFlagField(flags []uint64, index, row int, f uint32) {
	shift := uint(flagFieldBits * row)
	flags[index] = (flags[index] &^ (flagFieldMask64 << shift)) | uint64(f)<<shift
}

// flagFieldOf reads one row's flag bits out of a column word.
func flagFieldOf(word uint64, row int) uint32 {
	return uint32(word>>uint(flagFieldBits*row)) & flagFieldMask32
}

// cleanupRunMask selects the flag bits that stop a column from using run-length
// coding, replicated into all four row fields of a column word.
const cleanupRunMask = uint64(T1Visit|T1Sig|T1SigNeighbors) * 0x0001000100010001

// markSignificantNeighbours marks the eight neighbours of a coefficient that
// just became significant. The cardinal neighbours also carry the sign, which
// the sign context of a later coefficient reads.
//
// Rows above and below a sample live in the same column word unless the sample
// sits on a stripe boundary, where they move to the neighbouring stripe word,
// so the padded stripe above and below the block covers the edge rows.
func markSignificantNeighbours(flags []uint64, width, x, y int) {
	flagStride := width + 2
	s := y >> 2
	r := y & 3
	base := (s+1)*flagStride + x + 1
	shift := uint(flagFieldBits * r)
	sign := flagFieldOf(flags[base], r) & T1Sign

	// Word and field of the row above and below this one.
	upBase, downBase := base, base
	upShift, downShift := uint(flagFieldBits*3), uint(0)
	if r != 0 {
		upShift = uint(flagFieldBits * (r - 1))
	} else {
		upBase = base - flagStride
	}
	if r != 3 {
		downShift = uint(flagFieldBits * (r + 1))
	} else {
		downBase = base + flagStride
	}

	upSign, downSign, westSign, eastSign := uint64(0), uint64(0), uint64(0), uint64(0)
	if sign != 0 {
		upSign, downSign = T1SignS, T1SignN
		westSign, eastSign = T1SignE, T1SignW
	}

	// Cardinal neighbours carry significance and sign.
	flags[upBase] |= (uint64(T1SigS) | upSign) << upShift
	flags[downBase] |= (uint64(T1SigN) | downSign) << downShift
	flags[base-1] |= (uint64(T1SigE) | westSign) << shift
	flags[base+1] |= (uint64(T1SigW) | eastSign) << shift

	// Diagonal neighbours carry significance only.
	flags[upBase-1] |= uint64(T1SigSE) << upShift
	flags[upBase+1] |= uint64(T1SigSW) << upShift
	flags[downBase-1] |= uint64(T1SigNE) << downShift
	flags[downBase+1] |= uint64(T1SigNW) << downShift
}

// updateNeighborFlags marks the neighbours of a coefficient of the decoder's
// block that just became significant.
func (t1 *Decoder) updateNeighborFlags(x, y int) {
	markSignificantNeighbours(t1.flags, t1.width, x, y)
}

// clearVisitFlags drops the visit bit of the decoder's block.
func (t1 *Decoder) clearVisitFlags() {
	clearVisitField(t1.flags)
}

func (t1 *Decoder) stripeCount() int { return stripeCountOf(t1.height) }
func (t1 *Decoder) dataStride() int  { return dataStrideOf(t1.width) }
func (t1 *Decoder) dataSize() int    { return dataSizeOf(t1.width, t1.height) }
func (t1 *Decoder) flagSize() int    { return flagSizeOf(t1.width, t1.height) }
