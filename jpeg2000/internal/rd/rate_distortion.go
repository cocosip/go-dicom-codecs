// Package rd implements the rate-distortion layer allocation shared by the
// classic and HTJ2K JPEG 2000 engines.
package rd

import (
	"math"
	"sort"

	"github.com/cocosip/go-dicom-codecs/jpeg2000/internal/t2"
)

// LayerAllocation represents pass allocation for quality layers
type LayerAllocation struct {
	// Number of layers
	NumLayers int

	// Pass allocation for each code-block
	// [codeblock_index][layer] = number of passes included up to this layer
	// Example: if CodeBlockPasses[0] = [3, 7, 10], then:
	//   - Layer 0: includes passes 0-2 (3 passes)
	//   - Layer 1: includes passes 0-6 (7 passes total, 4 new)
	//   - Layer 2: includes passes 0-9 (10 passes total, 3 new)
	CodeBlockPasses [][]int
}

// CodeBlockContribution represents rate-distortion contribution of a code-block pass
type CodeBlockContribution struct {
	CodeBlockIndex int     // Index of the code-block
	PassIndex      int     // Index of the pass (0-based)
	Rate           float64 // Size in bytes
	Distortion     float64 // Distortion reduction (lower is better)
	Slope          float64 // Rate-distortion slope (distortion/rate)
}

// AllocateLayersSimple performs simple layer allocation based on pass distribution
// This is a simplified version that doesn't require full PCRD-opt
//
// Strategy:
// - Divide total passes evenly across layers
// - Layer 0 gets first 1/N of passes
// - Layer 1 gets first 2/N of passes
// - Layer N-1 gets all passes
func AllocateLayersSimple(totalPasses int, numLayers int, numCodeBlocks int) *LayerAllocation {
	if numLayers <= 0 {
		numLayers = 1
	}

	if numLayers == 1 {
		// Single layer: include all passes
		alloc := &LayerAllocation{
			NumLayers:       1,
			CodeBlockPasses: make([][]int, numCodeBlocks),
		}
		for i := 0; i < numCodeBlocks; i++ {
			alloc.CodeBlockPasses[i] = []int{totalPasses}
		}
		return alloc
	}

	alloc := &LayerAllocation{
		NumLayers:       numLayers,
		CodeBlockPasses: make([][]int, numCodeBlocks),
	}

	// Calculate cumulative passes for each layer
	// Using geometric progression for better quality distribution
	// Layer 0: ~25% of passes
	// Layer 1: ~50% of passes
	// Layer 2: ~75% of passes
	// Layer N-1: 100% of passes

	for cb := 0; cb < numCodeBlocks; cb++ {
		layerPasses := make([]int, numLayers)

		for layer := 0; layer < numLayers; layer++ {
			if layer == numLayers-1 {
				// Last layer: all passes
				layerPasses[layer] = totalPasses
			} else {
				// Progressive allocation: use exponential distribution
				// fraction = (layer+1) / numLayers raised to power 0.7
				fraction := math.Pow(float64(layer+1)/float64(numLayers), 0.7)
				passes := int(float64(totalPasses) * fraction)

				// Ensure at least 1 pass per layer and monotonically increasing
				if passes < layer+1 {
					passes = layer + 1
				}
				if passes > totalPasses {
					passes = totalPasses
				}

				layerPasses[layer] = passes
			}
		}

		alloc.CodeBlockPasses[cb] = layerPasses
	}

	return alloc
}

// AllocateLayersRateDistortion performs rate-distortion optimized layer allocation
// This implements a simplified PCRD-opt (Post-Compression Rate-Distortion optimization)
//
// Reference: ISO/IEC 15444-1:2019 Annex J.2
func AllocateLayersRateDistortion(
	codeBlockSizes [][]int, // [codeblock][pass] = size in bytes
	targetRates []float64, // Target rates for each layer (in bytes)
) *LayerAllocation {
	numCodeBlocks := len(codeBlockSizes)
	if numCodeBlocks == 0 {
		return &LayerAllocation{NumLayers: 1}
	}

	numLayers := len(targetRates)
	if numLayers == 0 {
		numLayers = 1
		// Default: use all data for single layer
		maxSize := 0.0
		for _, cbSizes := range codeBlockSizes {
			for _, size := range cbSizes {
				maxSize += float64(size)
			}
		}
		targetRates = []float64{maxSize}
	}

	alloc := &LayerAllocation{
		NumLayers:       numLayers,
		CodeBlockPasses: make([][]int, numCodeBlocks),
	}

	// Build list of all contributions
	contributions := make([]CodeBlockContribution, 0)
	for cbIdx, cbSizes := range codeBlockSizes {
		cumulativeSize := 0.0
		for passIdx, size := range cbSizes {
			cumulativeSize += float64(size)

			// Estimate distortion reduction (simplified)
			// In reality, this would be computed from actual distortion metrics
			// Higher bit-planes contribute more to distortion reduction
			distortionReduction := math.Pow(2.0, float64(len(cbSizes)-passIdx))

			slope := 0.0
			if cumulativeSize > 0 {
				slope = distortionReduction / cumulativeSize
			}

			contributions = append(contributions, CodeBlockContribution{
				CodeBlockIndex: cbIdx,
				PassIndex:      passIdx,
				Rate:           cumulativeSize,
				Distortion:     distortionReduction,
				Slope:          slope,
			})
		}
	}

	// Sort contributions by slope (descending - best contributions first)
	sort.Slice(contributions, func(i, j int) bool {
		return contributions[i].Slope > contributions[j].Slope
	})

	// Allocate contributions to layers based on target rates
	for cb := 0; cb < numCodeBlocks; cb++ {
		alloc.CodeBlockPasses[cb] = make([]int, numLayers)
	}

	for layerIdx := 0; layerIdx < numLayers; layerIdx++ {
		targetRate := targetRates[layerIdx]
		currentRate := 0.0

		// Include contributions until we reach target rate
		for _, contrib := range contributions {
			if currentRate >= targetRate {
				break
			}

			cbIdx := contrib.CodeBlockIndex
			passIdx := contrib.PassIndex

			// Update layer allocation
			if alloc.CodeBlockPasses[cbIdx][layerIdx] <= passIdx {
				alloc.CodeBlockPasses[cbIdx][layerIdx] = passIdx + 1
			}

			currentRate = contrib.Rate
		}

		// Ensure monotonically increasing passes across layers
		if layerIdx > 0 {
			for cb := 0; cb < numCodeBlocks; cb++ {
				if alloc.CodeBlockPasses[cb][layerIdx] < alloc.CodeBlockPasses[cb][layerIdx-1] {
					alloc.CodeBlockPasses[cb][layerIdx] = alloc.CodeBlockPasses[cb][layerIdx-1]
				}
			}
		}
	}

	return alloc
}

// AllocateLayersRateDistortionPasses performs PCRD-like allocation using per-pass rate/distortion.
// passesPerBlock: [codeblock][pass] PassData with cumulative rate/distortion.
// targetBudget: total byte budget for the final layer (cumulative). If <=0, uses full rate.
func AllocateLayersRateDistortionPasses(
	passesPerBlock [][]t2.PassData,
	numLayers int,
	targetBudget float64,
) *LayerAllocation {
	numBlocks := len(passesPerBlock)
	if numBlocks == 0 {
		if numLayers <= 0 {
			numLayers = 1
		}
		return &LayerAllocation{NumLayers: numLayers}
	}
	if numLayers <= 0 {
		numLayers = 1
	}
	alloc := &LayerAllocation{
		NumLayers:       numLayers,
		CodeBlockPasses: make([][]int, numBlocks),
	}
	for i := 0; i < numBlocks; i++ {
		alloc.CodeBlockPasses[i] = make([]int, numLayers)
	}

	if numLayers == 1 {
		for cb := 0; cb < numBlocks; cb++ {
			alloc.CodeBlockPasses[cb][0] = len(passesPerBlock[cb])
		}
		return alloc
	}

	type contrib struct {
		CodeBlockIndex int
		PassIndex      int
		Rate           int
		Distortion     float64
		Slope          float64
	}

	contribs := make([]contrib, 0)
	totalRate := 0.0
	for cbIdx, passes := range passesPerBlock {
		prevRate := 0
		prevDist := 0.0
		for pi, p := range passes {
			cumRate := p.ActualBytes
			if cumRate == 0 {
				cumRate = p.Rate
			}
			incRate := cumRate - prevRate
			if incRate <= 0 {
				incRate = 1
			}
			incDist := p.Distortion - prevDist
			if incDist < 0 {
				incDist = 0
			}
			slope := 0.0
			if incRate > 0 {
				slope = incDist / float64(incRate)
			}
			contribs = append(contribs, contrib{
				CodeBlockIndex: cbIdx,
				PassIndex:      pi,
				Rate:           incRate,
				Distortion:     incDist,
				Slope:          slope,
			})
			prevRate = cumRate
			prevDist = p.Distortion
		}
		totalRate += float64(getPassBytes(passes, len(passes)))
	}

	// Clamp budget
	if targetBudget <= 0 || targetBudget > totalRate {
		targetBudget = totalRate
	}

	sort.Slice(contribs, func(i, j int) bool {
		return contribs[i].Slope > contribs[j].Slope
	})

	// Build cumulative targets per layer (progressive fraction of final budget)
	targetRates := make([]float64, numLayers)
	for layer := 0; layer < numLayers; layer++ {
		frac := math.Pow(float64(layer+1)/float64(numLayers), 1.1)
		targetRates[layer] = targetBudget * frac
	}

	selected := make([]int, numBlocks) // passes selected (cumulative) for current layer
	for layer := 0; layer < numLayers; layer++ {
		currentRate := 0.0
		// rate contributed by already selected passes (previous layers)
		for cb := 0; cb < numBlocks; cb++ {
			currentRate += float64(getPassBytes(passesPerBlock[cb], selected[cb]))
		}

		budget := targetRates[layer]
		for _, c := range contribs {
			if currentRate >= budget {
				break
			}
			if c.PassIndex+1 <= selected[c.CodeBlockIndex] {
				continue
			}
			newCount := c.PassIndex + 1
			delta := getPassBytes(passesPerBlock[c.CodeBlockIndex], newCount) - getPassBytes(passesPerBlock[c.CodeBlockIndex], selected[c.CodeBlockIndex])
			if delta <= 0 {
				continue
			}
			selected[c.CodeBlockIndex] = newCount
			currentRate += float64(delta)
		}

		// Record allocation for this layer
		for cb := 0; cb < numBlocks; cb++ {
			alloc.CodeBlockPasses[cb][layer] = selected[cb]
			// Ensure monotonic
			if layer > 0 && alloc.CodeBlockPasses[cb][layer] < alloc.CodeBlockPasses[cb][layer-1] {
				alloc.CodeBlockPasses[cb][layer] = alloc.CodeBlockPasses[cb][layer-1]
			}
		}
	}

	return alloc
}

func getPassBytes(passes []t2.PassData, count int) int {
	if count <= 0 {
		return 0
	}
	if count > len(passes) {
		count = len(passes)
	}
	b := passes[count-1].ActualBytes
	if b == 0 {
		b = passes[count-1].Rate
	}
	return b
}

func computeIncrementals(passesPerBlock [][]t2.PassData) ([][]float64, [][]int, float64) {
	numBlocks := len(passesPerBlock)
	slopes := make([][]float64, numBlocks)
	cumRates := make([][]int, numBlocks)
	maxSlope := 0.0
	for i := 0; i < numBlocks; i++ {
		p := passesPerBlock[i]
		slopes[i] = make([]float64, len(p))
		cumRates[i] = make([]int, len(p))
		prevRate := 0
		prevDist := 0.0
		for j := 0; j < len(p); j++ {
			r := p[j].ActualBytes
			if r == 0 {
				r = p[j].Rate
			}
			inc := r - prevRate
			if inc <= 0 {
				inc = 1
			}
			d := p[j].Distortion - prevDist
			if d < 0 {
				d = 0
			}
			s := d / float64(inc)
			slopes[i][j] = s
			if s > maxSlope {
				maxSlope = s
			}
			cumRates[i][j] = r
			prevRate = r
			prevDist = p[j].Distortion
		}
	}
	return slopes, cumRates, maxSlope
}

func truncateAtLambda(passesPerBlock [][]t2.PassData, slopes [][]float64, _ [][]int, lambda float64, minPasses []int) ([]int, float64) {
	numBlocks := len(passesPerBlock)
	selected := make([]int, numBlocks)
	total := 0.0
	for i := 0; i < numBlocks; i++ {
		count := 0
		for j := 0; j < len(passesPerBlock[i]); j++ {
			if slopes[i][j] >= lambda {
				count = j + 1
			} else {
				break
			}
		}
		if minPasses != nil && i < len(minPasses) && count < minPasses[i] {
			count = minPasses[i]
		}
		selected[i] = count
		total += float64(getPassBytes(passesPerBlock[i], count))
	}
	return selected, total
}

// FindOptimalLambda computes the lambda yielding target rate via PCRD-style truncation.
func FindOptimalLambda(passesPerBlock [][]t2.PassData, targetRate float64, tolerance float64, minPasses []int) (float64, []int, float64) {
	if tolerance <= 0 {
		tolerance = 0.01
	}
	slopes, cumRates, maxSlope := computeIncrementals(passesPerBlock)
	low := 0.0
	high := maxSlope
	var sel []int
	var rate float64
	for iter := 0; iter < 32; iter++ {
		mid := (low + high) * 0.5
		s, r := truncateAtLambda(passesPerBlock, slopes, cumRates, mid, minPasses)
		sel = s
		rate = r
		if targetRate <= 0 {
			break
		}
		if math.Abs(rate-targetRate) <= targetRate*tolerance {
			return mid, sel, rate
		}
		if rate > targetRate {
			low = mid
		} else {
			high = mid
		}
	}
	return high, sel, rate
}

// ComputeLayerBudgets splits total budget across layers according to strategy.
func ComputeLayerBudgets(totalBudget float64, numLayers int, strategy string) []float64 {
	if numLayers <= 0 {
		numLayers = 1
	}
	budgets := make([]float64, numLayers)
	switch strategy {
	case "EQUAL_RATE":
		for i := 0; i < numLayers; i++ {
			frac := float64(i+1) / float64(numLayers)
			budgets[i] = totalBudget * frac
		}
	case "EQUAL_QUALITY":
		for i := 0; i < numLayers; i++ {
			frac := math.Pow(float64(i+1)/float64(numLayers), 0.9)
			budgets[i] = totalBudget * frac
		}
	case "ADAPTIVE":
		for i := 0; i < numLayers; i++ {
			frac := math.Pow(float64(i+1)/float64(numLayers), 1.05)
			budgets[i] = totalBudget * frac
		}
	default:
		for i := 0; i < numLayers; i++ {
			frac := math.Pow(float64(i+1)/float64(numLayers), 1.1)
			budgets[i] = totalBudget * frac
		}
	}
	return budgets
}

// AllocateLayersWithLambda assigns code-block passes per layer based on lambda optimization.
func AllocateLayersWithLambda(passesPerBlock [][]t2.PassData, numLayers int, layerBudgets []float64, tolerance float64) *LayerAllocation {
	numBlocks := len(passesPerBlock)
	if numBlocks == 0 {
		if numLayers <= 0 {
			numLayers = 1
		}
		return &LayerAllocation{NumLayers: numLayers}
	}
	if numLayers <= 0 {
		numLayers = 1
	}
	alloc := &LayerAllocation{
		NumLayers:       numLayers,
		CodeBlockPasses: make([][]int, numBlocks),
	}
	for i := 0; i < numBlocks; i++ {
		alloc.CodeBlockPasses[i] = make([]int, numLayers)
	}
	selected := make([]int, numBlocks)
	totalRate := 0.0
	for cb := 0; cb < numBlocks; cb++ {
		totalRate += float64(getPassBytes(passesPerBlock[cb], len(passesPerBlock[cb])))
	}
	for layer := 0; layer < numLayers; layer++ {
		budgetCum := totalRate
		if layer < len(layerBudgets) && layerBudgets[layer] > 0 && layerBudgets[layer] < totalRate {
			budgetCum = layerBudgets[layer]
		}
		// Base rate already selected in previous layers
		baseRate := 0.0
		for cb := 0; cb < numBlocks; cb++ {
			baseRate += float64(getPassBytes(passesPerBlock[cb], selected[cb]))
		}
		remBudget := budgetCum - baseRate
		if remBudget < 0 {
			remBudget = 0
		}
		minPasses := make([]int, numBlocks)
		for i := 0; i < numBlocks; i++ {
			if remBudget > 0 && len(passesPerBlock[i]) > 0 {
				minPasses[i] = 1
			}
			if selected[i] > minPasses[i] {
				minPasses[i] = selected[i]
			}
		}
		_, sel, _ := FindOptimalLambda(passesPerBlock, remBudget, tolerance, minPasses)
		sel = adjustSelectionToBudget(passesPerBlock, selected, sel, remBudget)
		for cb := 0; cb < numBlocks; cb++ {
			if sel[cb] < selected[cb] {
				sel[cb] = selected[cb]
			}
			alloc.CodeBlockPasses[cb][layer] = sel[cb]
		}
		copy(selected, sel)
	}
	return alloc
}

// AllocateLayersThreshold approximates the reference's tcd_makelayer loop:
// each positive-rate layer selects all remaining passes whose incremental
// distortion/rate slope is above a searched threshold; a zero-rate layer takes
// all remaining passes.
//
// The search measures a candidate by summing the collected pass lengths, so it
// never re-encodes a packet to find out how many bytes a layer would carry.
// Packet header bytes are not modelled: an intermediate layer's real size can
// exceed its byte target by the packet headers, which costs nothing on the
// all-pass final layer.
func AllocateLayersThreshold(passesPerBlock [][]t2.PassData, layerBudgets []float64) *LayerAllocation {
	return AllocateLayersThresholdMeasured(passesPerBlock, layerBudgets, nil)
}

// PacketRateMeasurer reports cumulative packet bytes through a candidate layer.
type PacketRateMeasurer func(layer int, selected []int, committed [][]int) (int, error)

// AllocateLayersThresholdMeasured mirrors the reference's threshold search.
// When measurer is provided it validates each temporary makelayer selection
// with packet header+body bytes, equivalent to t2_encode_packets(THRESH_CALC).
func AllocateLayersThresholdMeasured(passesPerBlock [][]t2.PassData, layerBudgets []float64, measurer PacketRateMeasurer) *LayerAllocation {
	numBlocks := len(passesPerBlock)
	numLayers := len(layerBudgets)
	if numLayers <= 0 {
		numLayers = 1
	}
	alloc := &LayerAllocation{
		NumLayers:       numLayers,
		CodeBlockPasses: make([][]int, numBlocks),
	}
	for i := range alloc.CodeBlockPasses {
		alloc.CodeBlockPasses[i] = make([]int, numLayers)
	}
	if numBlocks == 0 {
		return alloc
	}

	selected := make([]int, numBlocks)
	tables := newPassTables(passesPerBlock)
	minSlope, maxSlope := rdSlopeRange(passesPerBlock)
	fullRate := 0.0
	for i, passes := range passesPerBlock {
		fullRate += float64(getPassBytes(passes, len(passes)))
		if len(passes) == 0 {
			selected[i] = 0
		}
	}

	for layer := 0; layer < numLayers; layer++ {
		budget := fullRate
		if layer < len(layerBudgets) {
			budget = layerBudgets[layer]
		}
		if budget <= 0 {
			for cb, passes := range passesPerBlock {
				selected[cb] = len(passes)
				alloc.CodeBlockPasses[cb][layer] = selected[cb]
			}
			continue
		}
		// Two scratch selections ping-pong so the bisection allocates nothing
		// and can still compare against the previous iteration.
		cur := make([]int, numBlocks)
		prev := make([]int, numBlocks)
		if budget >= fullRate {
			// A positive reference rate target still applies the threshold rule.
			// This retains all rate-bearing passes while excluding trailing passes
			// with neither bytes nor distortion reduction.
			tables.selectThreshold(selected, cur, 0)
			copy(selected, cur)
			for cb := range passesPerBlock {
				alloc.CodeBlockPasses[cb][layer] = selected[cb]
			}
			continue
		}

		lo, hi := minSlope, maxSlope
		thresh := 0.0
		stableThresh := 0.0
		lastLayerAllocationOK := false
		for i := 0; i < 128; i++ {
			newThresh := (lo + hi) * 0.5
			if math.Abs(newThresh-thresh) <= 0.5*1e-5*thresh {
				break
			}
			thresh = newThresh
			tables.selectThreshold(selected, cur, thresh)
			allocationSame := i != 0 && sameSelection(cur, prev)
			cur, prev = prev, cur
			candidate := prev

			allocationOK := true
			if allocationSame && !lastLayerAllocationOK {
				allocationOK = false
			} else if !allocationSame {
				rate := selectionRate(passesPerBlock, candidate)
				if measurer != nil {
					if measured, err := measurer(layer, candidate, alloc.CodeBlockPasses); err == nil {
						rate = float64(measured)
					}
				}
				allocationOK = rate <= budget
			}

			if !allocationOK {
				lastLayerAllocationOK = false
				lo = thresh
				continue
			}

			lastLayerAllocationOK = true
			hi = thresh
			stableThresh = thresh
		}

		goodThresh := thresh
		if stableThresh != 0 {
			goodThresh = stableThresh
		}
		tables.selectThreshold(selected, cur, goodThresh)
		copy(selected, cur)
		for cb := range passesPerBlock {
			alloc.CodeBlockPasses[cb][layer] = selected[cb]
			if layer > 0 && alloc.CodeBlockPasses[cb][layer] < alloc.CodeBlockPasses[cb][layer-1] {
				alloc.CodeBlockPasses[cb][layer] = alloc.CodeBlockPasses[cb][layer-1]
				selected[cb] = alloc.CodeBlockPasses[cb][layer]
			}
		}
	}
	return alloc
}

func sameSelection(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func rdSlopeRange(passesPerBlock [][]t2.PassData) (float64, float64) {
	minSlope := math.MaxFloat64
	maxSlope := 0.0
	for _, passes := range passesPerBlock {
		prevRate := 0
		prevDist := 0.0
		for _, p := range passes {
			rate := p.Rate
			if rate == 0 {
				rate = p.ActualBytes
			}
			dr := rate - prevRate
			dd := p.Distortion - prevDist
			if dr > 0 {
				slope := dd / float64(dr)
				if slope < minSlope {
					minSlope = slope
				}
				if slope > maxSlope {
					maxSlope = slope
				}
			}
			prevRate = rate
			prevDist = p.Distortion
		}
	}
	if minSlope == math.MaxFloat64 {
		minSlope = 0
	}
	return minSlope, maxSlope
}

func selectThreshold(passesPerBlock [][]t2.PassData, selected []int, threshold float64) []int {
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

// passTables holds every pass's cumulative rate and distortion as flat arrays.
// The layer allocation scans all remaining passes for every candidate
// threshold, and the pass fields cost a load plus a zero-rate branch each time;
// the packed arrays keep the bisection down to two loads per pass. Each block's
// slice starts with a zero entry so the baseline before the first pass is
// addressed the same way as the baseline after it.
type passTables struct {
	rate [][]int
	dist [][]float64
}

func newPassTables(passesPerBlock [][]t2.PassData) passTables {
	t := passTables{
		rate: make([][]int, len(passesPerBlock)),
		dist: make([][]float64, len(passesPerBlock)),
	}
	for cb, passes := range passesPerBlock {
		rate := make([]int, len(passes)+1)
		dist := make([]float64, len(passes)+1)
		for i, p := range passes {
			bytes := p.Rate
			if bytes == 0 {
				bytes = p.ActualBytes
			}
			rate[i+1] = bytes
			dist[i+1] = p.Distortion
		}
		t.rate[cb] = rate
		t.dist[cb] = dist
	}
	return t
}

// selectThreshold mirrors selectThreshold over the packed pass tables, writing
// the per-block pass counts into out instead of allocating them.
func (t *passTables) selectThreshold(selected, out []int, threshold float64) {
	const dblEpsilon = 2.220446049250313e-16
	copy(out, selected)
	for cb, rate := range t.rate {
		dist := t.dist[cb]
		n := selected[cb]
		// n is the number of selected passes, so the baseline pass is the entry
		// at index n; a selection moves the baseline to the pass just tested.
		baseRate := rate[n]
		baseDist := dist[n]
		for passIdx := n; passIdx < len(rate)-1; passIdx++ {
			nextRate := rate[passIdx+1]
			nextDist := dist[passIdx+1]
			dr := nextRate - baseRate
			dd := nextDist - baseDist
			if dr == 0 {
				if dd != 0 {
					n = passIdx + 1
					baseRate, baseDist = nextRate, nextDist
				}
				continue
			}
			if threshold-dd/float64(dr) < dblEpsilon {
				n = passIdx + 1
				baseRate, baseDist = nextRate, nextDist
			}
		}
		out[cb] = n
	}
}

func selectionRate(passesPerBlock [][]t2.PassData, selected []int) float64 {
	total := 0.0
	for cb, passes := range passesPerBlock {
		selBytes := getPassBytes(passes, selected[cb])
		total += float64(selBytes)
	}
	return total
}

func adjustSelectionToBudget(passesPerBlock [][]t2.PassData, prev []int, selected []int, targetBudget float64) []int {
	if targetBudget <= 0 {
		return selected
	}
	numBlocks := len(passesPerBlock)
	current := 0.0
	for i := 0; i < numBlocks; i++ {
		base := getPassBytes(passesPerBlock[i], selected[i]) - getPassBytes(passesPerBlock[i], prev[i])
		newPasses := selected[i] - prev[i]
		meta := 0
		if newPasses > 0 {
			meta = 1 + 2*newPasses
		}
		current += float64(base + meta)
	}
	if current < targetBudget {
		type inc struct {
			idx, next int
			delta     int
			slope     float64
		}
		incs := make([]inc, 0)
		for i := 0; i < numBlocks; i++ {
			p := passesPerBlock[i]
			if selected[i] < len(p) {
				next := selected[i] + 1
				delta := getPassBytes(p, next) - getPassBytes(p, selected[i])
				newPasses := selected[i] - prev[i]
				if newPasses == 0 {
					delta += 3
				} else {
					delta += 2
				}
				if delta > 0 {
					if selected[i] > 0 {
						_ = p[selected[i]-1].ActualBytes
						_ = p[selected[i]-1].Rate
					}
					incRate := delta
					incDist := p[next-1].Distortion
					if selected[i] > 0 {
						incDist -= p[selected[i]-1].Distortion
					}
					s := 0.0
					if incRate > 0 {
						s = incDist / float64(incRate)
					}
					incs = append(incs, inc{idx: i, next: next, delta: delta, slope: s})
				}
			}
		}
		sort.Slice(incs, func(a, b int) bool { return incs[a].slope > incs[b].slope })
		for _, c := range incs {
			if current >= targetBudget {
				break
			}
			selected[c.idx] = c.next
			current += float64(c.delta)
		}
		return selected
	}
	if current > targetBudget {
		type dec struct {
			idx, prev int
			delta     int
			slope     float64
		}
		decs := make([]dec, 0)
		for i := 0; i < numBlocks; i++ {
			p := passesPerBlock[i]
			if selected[i] > 0 {
				prevPassIdx := selected[i] - 1
				delta := getPassBytes(p, selected[i]) - getPassBytes(p, prevPassIdx)
				newPasses := selected[i] - prev[i]
				if newPasses == 1 {
					delta += 3
				} else if newPasses > 1 {
					delta += 2
				}
				if delta > 0 {
					incRate := delta
					incDist := p[selected[i]-1].Distortion
					if prevPassIdx >= 0 {
						incDist -= p[prevPassIdx].Distortion
					}
					s := 0.0
					if incRate > 0 {
						s = incDist / float64(incRate)
					}
					decs = append(decs, dec{idx: i, prev: prevPassIdx, delta: delta, slope: s})
				}
			}
		}
		sort.Slice(decs, func(a, b int) bool { return decs[a].slope < decs[b].slope })
		for _, c := range decs {
			if current <= targetBudget {
				break
			}
			selected[c.idx] = c.prev
			current -= float64(c.delta)
		}
		return selected
	}
	return selected
}

// MeasureLayerSelectionBytes measures packet bytes for a candidate
// reference-style layer selection without mutating the final block assignments.
func MeasureLayerSelectionBytes(packetEncs []*t2.PacketEncoder, blocks []*t2.PrecinctCodeBlock, numLayers int, layer int, selected []int, committed [][]int) (int, error) {
	return NewLayerMeasurer(packetEncs, blocks, numLayers)(layer, selected, committed)
}

// layerMeasurer measures candidate layer selections, keeping the snapshot it
// needs for every code block in buffers it reuses: a probe runs about a hundred
// times per encode, and each one has to remember and restore the assignment of
// every block because encoding the headers mutates them.
type layerMeasurer struct {
	packetEncs []*t2.PacketEncoder
	blocks     []*t2.PrecinctCodeBlock
	numLayers  int
	passes     [][]int    // per block: the pre-probe layer passes
	data       [][][]byte // per block: the pre-probe layer data
	numLenBits []int
	included   []bool
}

// NewLayerMeasurer returns a packet-rate measurer that amortises its scratch
// across probes. The blocks it is given must outlive the measurer.
func NewLayerMeasurer(packetEncs []*t2.PacketEncoder, blocks []*t2.PrecinctCodeBlock, numLayers int) PacketRateMeasurer {
	m := &layerMeasurer{
		packetEncs: packetEncs,
		blocks:     blocks,
		numLayers:  numLayers,
		passes:     make([][]int, len(blocks)),
		data:       make([][][]byte, len(blocks)),
		numLenBits: make([]int, len(blocks)),
		included:   make([]bool, len(blocks)),
	}
	return m.measure
}

func (m *layerMeasurer) snapshot() {
	for i, cb := range m.blocks {
		if cb == nil {
			continue
		}
		m.passes[i] = append(m.passes[i][:0], cb.LayerPasses...)
		m.data[i] = append(m.data[i][:0], cb.LayerData...)
		m.numLenBits[i] = cb.NumLenBits
		m.included[i] = cb.Included
	}
}

func (m *layerMeasurer) restore() {
	for i, cb := range m.blocks {
		if cb == nil {
			continue
		}
		cb.LayerPasses = append(cb.LayerPasses[:0], m.passes[i]...)
		cb.LayerData = append(cb.LayerData[:0], m.data[i]...)
		cb.NumLenBits = m.numLenBits[i]
		cb.Included = m.included[i]
	}
}

func (m *layerMeasurer) measure(layer int, selected []int, committed [][]int) (int, error) {
	m.snapshot()
	applyCandidateLayerAssignments(m.blocks, m.numLayers, layer, selected, committed)
	defer m.restore()

	// A probe only needs the total, so the encoders accumulate it instead of
	// materializing packets: the tag trees still advance identically, so the
	// measured total is the same bytes the real packets would carry.
	measuring := make([]*t2.PacketEncoder, 0, len(m.packetEncs))
	for _, pe := range m.packetEncs {
		if pe == nil {
			continue
		}
		pe.SetMeasureOnly(true)
		measuring = append(measuring, pe)
	}
	defer func() {
		for _, pe := range measuring {
			pe.SetMeasureOnly(false)
		}
	}()

	total := 0
	for _, pe := range measuring {
		pe.ResetState()
		if _, err := pe.EncodePacketsToLayer(layer + 1); err != nil {
			return 0, err
		}
		total += pe.MeasuredBytes()
	}
	return total, nil
}

func applyCandidateLayerAssignments(blocks []*t2.PrecinctCodeBlock, numLayers int, layer int, selected []int, committed [][]int) {
	for idx, cb := range blocks {
		if cb == nil {
			continue
		}
		if len(cb.LayerPasses) < numLayers {
			if cap(cb.LayerPasses) >= numLayers {
				// The restore truncated this slice, so the capacity a previous
				// probe grew is reused instead of allocated again.
				cb.LayerPasses = cb.LayerPasses[:numLayers]
			} else {
				next := make([]int, numLayers)
				copy(next, cb.LayerPasses)
				cb.LayerPasses = next
			}
		}
		if len(cb.LayerData) < numLayers {
			if cap(cb.LayerData) >= numLayers {
				cb.LayerData = cb.LayerData[:numLayers]
			} else {
				next := make([][]byte, numLayers)
				copy(next, cb.LayerData)
				cb.LayerData = next
			}
		}
		for l := 0; l <= layer && l < numLayers; l++ {
			passCount := 0
			if l == layer {
				if idx < len(selected) {
					passCount = selected[idx]
				}
			} else if idx < len(committed) && l < len(committed[idx]) {
				passCount = committed[idx][l]
			}
			applyCandidateLayerData(cb, l, passCount)
		}
	}
}

func applyCandidateLayerData(cb *t2.PrecinctCodeBlock, layer, passCount int) {
	if passCount < 0 {
		passCount = 0
	}
	if passCount > len(cb.Passes) {
		passCount = len(cb.Passes)
	}
	cb.LayerPasses[layer] = passCount
	start := 0
	if layer > 0 {
		prevPasses := cb.LayerPasses[layer-1]
		if prevPasses > 0 && prevPasses <= len(cb.Passes) {
			start = cb.Passes[prevPasses-1].Rate
			if start == 0 {
				start = cb.Passes[prevPasses-1].ActualBytes
			}
		}
	}
	end := start
	if passCount > 0 {
		end = cb.Passes[passCount-1].Rate
		if end == 0 {
			end = cb.Passes[passCount-1].ActualBytes
		}
	}
	if end < start {
		end = start
	}
	if start < 0 {
		start = 0
	}
	if end > len(cb.CompleteData) {
		end = len(cb.CompleteData)
	}
	if start > end {
		start = end
	}
	cb.LayerData[layer] = cb.CompleteData[start:end]
}

// PacketLen returns the code-block contribution bytes an encoded packet
// carries. Encoder packets stream them from CodeBlockIncls; parsed packets keep
// one contiguous Body.
func PacketLen(p t2.Packet) int {
	if p.Body != nil {
		return len(p.Body)
	}
	total := 0
	for i := range p.CodeBlockIncls {
		if p.CodeBlockIncls[i].Included {
			total += len(p.CodeBlockIncls[i].Data)
		}
	}
	return total
}

// GetPassesForLayer returns the number of passes to include for a code-block in a specific layer
func (la *LayerAllocation) GetPassesForLayer(codeBlockIndex, layer int) int {
	if codeBlockIndex >= len(la.CodeBlockPasses) {
		return 0
	}
	if layer >= len(la.CodeBlockPasses[codeBlockIndex]) {
		return 0
	}
	return la.CodeBlockPasses[codeBlockIndex][layer]
}

// GetNewPassesForLayer returns the number of NEW passes added in this layer
// (i.e., passes not included in previous layer)
func (la *LayerAllocation) GetNewPassesForLayer(codeBlockIndex, layer int) int {
	if codeBlockIndex >= len(la.CodeBlockPasses) {
		return 0
	}
	if layer >= len(la.CodeBlockPasses[codeBlockIndex]) {
		return 0
	}

	currentPasses := la.CodeBlockPasses[codeBlockIndex][layer]
	if layer == 0 {
		return currentPasses
	}

	previousPasses := la.CodeBlockPasses[codeBlockIndex][layer-1]
	return currentPasses - previousPasses
}
