package t1

// The block layout follows the reference coders. `data` keeps the four rows of
// a column adjacent so a stripe's column is one contiguous run of samples, and
// `flags` keeps one 64-bit word per column and stripe. Both directions pack
// three bits per row into that word - west neighbour, sample, east neighbour,
// with a virtual row above and below - so a sample's 3x3 neighbourhood is nine
// contiguous bits, as described in stripe_layout.go.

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

func (t1 *Decoder) stripeCount() int { return stripeCountOf(t1.height) }

