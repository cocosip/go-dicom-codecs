package rd

import "github.com/cocosip/go-dicom-codecs/jpeg2000/internal/t2"

// selectThresholdReference is the uncompressed per-pass form of the allocation
// threshold rule; the tests hold it against the packed-table implementation that
// the encoder actually runs.
func selectThresholdReference(passesPerBlock [][]t2.PassData, selected []int, threshold float64) []int {
	const dblEpsilon = 2.220446049250313e-16
	out := append([]int(nil), selected...)
	for cb, passes := range passesPerBlock {
		n := selected[cb]
		for passIdx := n; passIdx < len(passes); passIdx++ {
			prev := n - 1
			prevRate := 0
			prevDist := 0.0
			if prev >= 0 {
				prevRate = passes[prev].Rate
				if prevRate == 0 {
					prevRate = passes[prev].ActualBytes
				}
				prevDist = passes[prev].Distortion
			}
			rate := passes[passIdx].Rate
			if rate == 0 {
				rate = passes[passIdx].ActualBytes
			}
			dr := rate - prevRate
			dd := passes[passIdx].Distortion - prevDist
			if dr == 0 {
				if dd != 0 {
					n = passIdx + 1
				}
				continue
			}
			if threshold-(dd/float64(dr)) < dblEpsilon {
				n = passIdx + 1
			}
		}
		out[cb] = n
	}
	return out
}
