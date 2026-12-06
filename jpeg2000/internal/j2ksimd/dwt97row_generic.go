//go:build !amd64 || purego

package j2ksimd

import "math"

// dwt97Sub keeps the scalar float32 rounding boundary of the inverse lifting's
// subtraction, so a compiler that fuses multiply-subtract cannot change the
// fallback's coefficients.
func dwt97Sub(a, b float32) float32 {
	return math.Float32frombits(math.Float32bits(a - b))
}

// Forward97Cas0Row is the portable form of the cas0 forward 9/7 row lift. It
// splits the row into its even and odd samples in tmp, lifts the two arrays in
// place with the same operation order as the scalar line transform, and copies
// the split row back, which is the [L | H] layout the caller expects.
func Forward97Cas0Row(data, tmp []float32) {
	width := len(data)
	if width < 2 {
		return
	}
	sn := (width + 1) >> 1
	dn := width - sn
	even := tmp[:sn]
	odd := tmp[sn : sn+dn]

	for i := 0; i < dn; i++ {
		even[i] = data[2*i]
		odd[i] = data[2*i+1]
	}
	if sn > dn {
		even[sn-1] = data[2*(sn-1)]
	}

	alpha := float32(dwt97Alpha)
	beta := float32(dwt97Beta)
	gamma := float32(dwt97Gamma)
	delta := float32(dwt97Delta)

	// highStep: odd[i] += (even[i] + even[i+1]) * c. An even width leaves the
	// last odd sample mirroring the even sample before it.
	highStep := func(c float32) {
		for i := 0; i < sn-1; i++ {
			odd[i] = dwt97Add(odd[i], dwt97Mul(dwt97Add(even[i], even[i+1]), c))
		}
		if dn > sn-1 {
			i := dn - 1
			odd[i] = dwt97Add(odd[i], dwt97Mul(dwt97Add(even[i], even[i]), c))
		}
	}
	// lowStep: even[0] += (odd[0] + odd[0]) * c, then
	// even[i] += (odd[i-1] + odd[i]) * c. An odd width leaves the last even
	// sample mirroring the odd sample before it.
	lowStep := func(c float32) {
		even[0] = dwt97Add(even[0], dwt97Mul(dwt97Add(odd[0], odd[0]), c))
		for i := 1; i < dn; i++ {
			even[i] = dwt97Add(even[i], dwt97Mul(dwt97Add(odd[i-1], odd[i]), c))
		}
		if sn > dn {
			i := dn
			even[i] = dwt97Add(even[i], dwt97Mul(dwt97Add(odd[i-1], odd[i-1]), c))
		}
	}

	highStep(alpha)
	lowStep(beta)
	highStep(gamma)
	lowStep(delta)

	invK := float32(1) / float32(dwt97K)
	k := float32(dwt97K)
	for i := 0; i < sn; i++ {
		even[i] = dwt97Mul(even[i], invK)
	}
	for i := 0; i < dn; i++ {
		odd[i] = dwt97Mul(odd[i], k)
	}

	copy(data, tmp[:width])
}

// Inverse97Cas0Row is the portable form of the cas0 inverse 9/7 row lift. The
// row already holds [L | H], so the low-pass and high-pass samples are lifted
// in place and interleaved into tmp, which is copied back.
func Inverse97Cas0Row(data, tmp []float32, kLow, kHigh float32) {
	width := len(data)
	if width < 2 {
		return
	}
	lowCount := (width + 1) >> 1
	highCount := width - lowCount
	low := data[:lowCount]
	high := data[lowCount:]

	for i := range low {
		low[i] = dwt97Mul(low[i], kLow)
	}
	for i := range high {
		high[i] = dwt97Mul(high[i], kHigh)
	}

	delta := float32(dwt97Delta)
	gamma := float32(dwt97Gamma)
	beta := float32(dwt97Beta)
	alpha := float32(dwt97Alpha)

	// lowStep: low[0] -= delta * 2*high[0], then
	// low[i] -= c * (high[i-1] + high[i]). An odd width leaves the last low
	// sample mirroring the last high sample.
	lowStep := func(c float32) {
		low[0] = dwt97Sub(low[0], dwt97Mul(c, dwt97Add(high[0], high[0])))
		for i := 1; i < highCount; i++ {
			low[i] = dwt97Sub(low[i], dwt97Mul(c, dwt97Add(high[i-1], high[i])))
		}
		if lowCount > highCount {
			i := highCount
			low[i] = dwt97Sub(low[i], dwt97Mul(c, dwt97Add(high[i-1], high[i-1])))
		}
	}
	// highStep: high[i] -= c * (low[i] + low[i+1]); the last high sample
	// mirrors the last low one when the two counts are equal.
	highStep := func(c float32) {
		for i := 0; i < highCount-1; i++ {
			high[i] = dwt97Sub(high[i], dwt97Mul(c, dwt97Add(low[i], low[i+1])))
		}
		i := highCount - 1
		right := low[i]
		if lowCount > highCount {
			right = low[i+1]
		}
		high[i] = dwt97Sub(high[i], dwt97Mul(c, dwt97Add(low[i], right)))
	}

	lowStep(delta)
	highStep(gamma)
	lowStep(beta)
	highStep(alpha)

	for i := 0; i < highCount; i++ {
		tmp[2*i] = low[i]
		tmp[2*i+1] = high[i]
	}
	if lowCount > highCount {
		tmp[width-1] = low[lowCount-1]
	}
	copy(data, tmp[:width])
}
