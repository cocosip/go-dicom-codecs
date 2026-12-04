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
)

// stripeCount is the number of four-row stripes the block covers, with the last
// stripe padded out to four rows.
func (t1 *Decoder) stripeCount() int {
	return (t1.height + 3) >> 2
}

// dataStride is the number of coefficients in one stripe of the block.
func (t1 *Decoder) dataStride() int {
	return t1.width << 2
}

// dataSize is the coefficient count the padded stripe layout needs.
func (t1 *Decoder) dataSize() int {
	return t1.stripeCount() * t1.dataStride()
}

// flagSize is the flag word count, which carries one stripe of padding above
// and below the block so neighbour updates need no bounds checks.
func (t1 *Decoder) flagSize() int {
	return (t1.width + 2) * (t1.stripeCount() + 2)
}

// clearVisitFlags drops the visit bit of every row of every column word.
func (t1 *Decoder) clearVisitFlags() {
	mask := ^(uint64(T1Visit) * 0x0001000100010001)
	for i := range t1.flags {
		t1.flags[i] &= mask
	}
}

// updateNeighborFlags marks the eight neighbours of a coefficient that just
// became significant. The cardinal neighbours also carry the sign, which the
// sign context of a later coefficient reads.
//
// Rows above and below a sample live in the same column word unless the sample
// sits on a stripe boundary, where they move to the neighbouring stripe word,
// so the padded stripe above and below the block covers the edge rows.
func (t1 *Decoder) updateNeighborFlags(x, y int) {
	flagStride := t1.width + 2
	s := y >> 2
	r := y & 3
	base := (s+1)*flagStride + x + 1
	shift := uint(flagFieldBits * r)
	sign := uint32(t1.flags[base]>>shift) & flagFieldMask32 & T1Sign

	// Word and field of the row above and below this one.
	upBase, downBase := base, base
	upShift, downShift := uint(flagFieldBits*3), uint(0)
	if r != 0 {
		upShift = uint(flagFieldBits * (r - 1))
	}
	if r != 3 {
		downShift = uint(flagFieldBits * (r + 1))
	} else {
		downBase = base + flagStride
	}
	if r == 0 {
		upBase = base - flagStride
	}

	upSign, downSign, westSign, eastSign := uint64(0), uint64(0), uint64(0), uint64(0)
	if sign != 0 {
		upSign, downSign = T1SignS, T1SignN
		westSign, eastSign = T1SignE, T1SignW
	}

	// Cardinal neighbours carry significance and sign.
	t1.flags[upBase] |= (uint64(T1SigS) | upSign) << upShift
	t1.flags[downBase] |= (uint64(T1SigN) | downSign) << downShift
	t1.flags[base-1] |= (uint64(T1SigE) | westSign) << shift
	t1.flags[base+1] |= (uint64(T1SigW) | eastSign) << shift

	// Diagonal neighbours carry significance only.
	t1.flags[upBase-1] |= uint64(T1SigSE) << upShift
	t1.flags[upBase+1] |= uint64(T1SigSW) << upShift
	t1.flags[downBase-1] |= uint64(T1SigNE) << downShift
	t1.flags[downBase+1] |= uint64(T1SigNW) << downShift
}
