package jpegls

import "github.com/cocosip/go-dicom-codecs/internal/jpegls/runmode"

// Context holds the statistical model for a specific context
type Context struct {
	// The fields are 32-bit because the coding loops touch a random context on
	// every sample and the whole table has to stay inside the first level
	// cache; every value is bounded well below 2^31 by ISO/IEC 14495-1.
	A int32 // Running sum of prediction errors (for bias estimation)
	N int32 // Count of samples in this context
	B int32 // Bias correction term
	C int32 // Error accumulation counter
	// k caches the Golomb parameter so the coding loops can adjust it in
	// place instead of searching from zero on every sample.
	k int32
}

// NewContext creates a new context with initial values.
// The range parameter is the dynamic range (can be adjusted for NEAR>0).
func NewContext(rangeVal int) *Context {
	// ISO/IEC 14495-1, A.8, step 1.d and A.2.1
	// A_init = max(2, (RANGE + 32) / 64)
	aInit := max(2, (rangeVal+32)/64)

	return &Context{
		A: int32(aInit),
		N: 1, // Start with 1 to avoid division by zero
		B: 0,
		C: 0,
	}
}

// ComputeGolombParameter computes the Golomb-Rice coding parameter k.
// This matches the JPEG-LS reference implementation (ISO 14495-1, code segment A.10)
func (ctx *Context) ComputeGolombParameter() int {
	n, a := int(ctx.N), int(ctx.A)
	k := 0
	for (n<<uint(k)) < a && k < 16 {
		k++
	}
	return k
}

// UpdateContext updates context statistics after encoding/decoding a sample.
// This implements ISO 14495-1, Code segment A.12 — Variables update.
func (ctx *Context) UpdateContext(errValue, nearLossless, resetThreshold int) {
	a, b, n, c := int(ctx.A), int(ctx.B), int(ctx.N), int(ctx.C)
	const maxC = 127
	const minC = -128
	const overflowLimit = 65536 * 256 // the JPEG-LS reference overflow protection

	a += runmode.Abs(errValue)
	b += errValue * (2*nearLossless + 1)

	// the JPEG-LS reference overflow protection: check if context values exceed limits
	// This indicates corrupted or invalid encoded data
	if a >= overflowLimit || runmode.Abs(b) >= overflowLimit {
		// In Go we can't throw errors from this function, but this should never
		// happen with valid JPEG-LS data. Just clamp to prevent overflow.
		if a >= overflowLimit {
			a = overflowLimit - 1
		}
		if b >= overflowLimit {
			b = overflowLimit - 1
		} else if b <= -overflowLimit {
			b = -overflowLimit + 1
		}
	}

	if n == resetThreshold {
		a >>= 1
		b >>= 1
		n >>= 1
	}

	n++

	if b+n <= 0 {
		b += n
		if b <= -n {
			b = -n + 1
		}
		if c > minC {
			c--
		}
	} else if b > 0 {
		b -= n
		if b > 0 {
			b = 0
		}
		if c < maxC {
			c++
		}
	}
	ctx.A, ctx.B, ctx.C, ctx.N = int32(a), int32(b), int32(c), int32(n)
}

// GetPredictionCorrection returns the C value used to correct predictions.
func (ctx *Context) GetPredictionCorrection() int {
	return int(ctx.C)
}

// GetErrorCorrection returns the error correction value for the given Golomb parameter k.
// For lossless mode (NEAR=0):
//   - If k != 0: returns 0
//   - If k == 0: returns sign(2*B + N - 1)
func (ctx *Context) GetErrorCorrection(k int, nearLossless int) int {
	// If k is non-zero or using near-lossless mode, no correction
	if k != 0 || nearLossless != 0 {
		return 0
	}

	// Return sign of (2*B + N - 1)
	val := 2*int(ctx.B) + int(ctx.N) - 1
	if val < 0 {
		return -1
	}
	return 0
}

// ContextTable holds all contexts for encoding/decoding
type ContextTable struct {
	contexts []Context
	maxVal   int // Maximum sample value (e.g., 255 for 8-bit)
	rangeVal int // Dynamic range
	near     int // NEAR parameter
	reset    int // RESET interval
}

// NewContextTable creates a new context table.
func NewContextTable(maxVal, near, reset int) *ContextTable {
	// the JPEG-LS reference uses 365 contexts after sign symmetry (|ID| <= 364)
	numContexts := 365
	rangeVal := maxVal + 1
	if near > 0 {
		rangeVal = (maxVal+2*near)/(2*near+1) + 1
	}

	// One contiguous allocation keeps the per-sample context lookups in a
	// single cache-friendly block instead of 365 separate objects.
	aInit := max(2, (rangeVal+32)/64)
	contexts := make([]Context, numContexts)
	for i := range contexts {
		contexts[i] = Context{A: int32(aInit), N: 1}
	}

	if reset == 0 {
		reset = 64
	}

	return &ContextTable{
		contexts: contexts,
		maxVal:   maxVal,
		rangeVal: rangeVal,
		near:     near,
		reset:    reset,
	}
}

// GetContext returns the context for given (q1, q2, q3)
// Note: This is the old interface, kept for compatibility
// New code should use ComputeContextID and apply sign symmetry
func (ct *ContextTable) GetContext(q1, q2, q3 int) *Context {
	id := ComputeContextID(q1, q2, q3)
	// Apply sign symmetry
	sign := BitwiseSign(id)
	id = ApplySign(id, sign)

	if id < 0 || id >= len(ct.contexts) {
		// Safety fallback
		return &ct.contexts[0]
	}
	return &ct.contexts[id]
}

// CodingParameters capture derived values needed for JPEG-LS coding.
type CodingParameters struct {
	MaxVal int
	Near   int
	Range  int
	Qbpp   int
	Limit  int
	T1     int
	T2     int
	T3     int
	Reset  int
}

// ComputeCodingParameters computes derived JPEG-LS parameters matching the JPEG-LS reference defaults.
// the JPEG-LS reference default_traits.h:
// - range = compute_range_parameter(maximum_sample_value, near_lossless)
// - quantized_bits_per_pixel = log2_ceil(range)
// - bits_per_pixel = log2_ceil(maximum_sample_value)
// - limit = compute_limit_parameter(bits_per_pixel)  // Uses bits_per_pixel, NOT qbpp!
func ComputeCodingParameters(maxVal, near int, reset int) CodingParameters {
	rangeVal := maxVal + 1
	if near > 0 {
		rangeVal = (maxVal+2*near)/(2*near+1) + 1
	}

	// qbpp (quantized_bits_per_pixel) = ceil(log2(range))
	qbpp := bitsLen(rangeVal)

	// bitsPerPixel = ceil(log2(maximum_sample_value))
	// the JPEG-LS reference uses this for limit calculation, NOT qbpp!
	bitsPerPixel := bitsLen(maxVal)

	// LIMIT: the JPEG-LS reference uses bits_per_pixel (based on maxVal), not qbpp (based on range)
	// See default_traits.h line 43: limit{compute_limit_parameter(bits_per_pixel)}
	limit := 2 * (bitsPerPixel + max(8, bitsPerPixel))

	t1, t2, t3 := computeThresholds(maxVal, near)

	if reset == 0 {
		reset = 64
	}

	return CodingParameters{
		MaxVal: maxVal,
		Near:   near,
		Range:  rangeVal,
		Qbpp:   qbpp,
		Limit:  limit,
		T1:     t1,
		T2:     t2,
		T3:     t3,
		Reset:  reset,
	}
}

// clamp helper to keep thresholds within bounds.
func clamp(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// computeThresholds matches the JPEG-LS reference compute_default (ISO 14495-1, C.2.4.1.1.1 / Table C.3).
func computeThresholds(maxVal, near int) (int, int, int) {
	// defaults for MAXVAL=255 NEAR=0
	const (
		t1Default = 3
		t2Default = 7
		t3Default = 21
	)

	if maxVal >= 128 {
		factor := (min(maxVal, 4095) + 128) / 256
		t1 := clamp(factor*(t1Default-2)+2+3*near, near+1, maxVal)
		t2 := clamp(factor*(t2Default-3)+3+5*near, t1, maxVal)
		t3 := clamp(factor*(t3Default-4)+4+7*near, t2, maxVal)
		return t1, t2, t3
	}

	// maxVal < 128 branch from the JPEG-LS reference
	factor := 256 / (maxVal + 1)
	t1 := clamp(max(2, t1Default/factor+3*near), near+1, maxVal)
	t2 := clamp(max(3, t2Default/factor+5*near), t1, maxVal)
	t3 := clamp(max(4, t3Default/factor+7*near), t2, maxVal)
	return t1, t2, t3
}

// bitsLen returns ceil(log2(n)).
func bitsLen(n int) int {
	if n <= 1 {
		return 1
	}
	length := 0
	n--
	for n > 0 {
		n >>= 1
		length++
	}
	return length
}

// MapErrorValue maps signed err to non-negative (ISO/IEC 14495-1 A.5.2, the JPEG-LS reference apply_sign logic).
// Equivalent to (err << 1) ^ (err >> 31).
func MapErrorValue(err int) int {
	return (err << 1) ^ (err >> 31)
}

// UnmapErrorValue reverses MapErrorValue.
// Equivalent to (val >> 1) ^ (-(val & 1))
func UnmapErrorValue(val int) int {
	return (val >> 1) ^ (-(val & 1))
}

// CorrectPrediction applies bias correction and modulo reduction to prediction
func CorrectPrediction(prediction, bias, rangeVal int) int {
	prediction += bias

	// Apply modulo reduction to keep in valid range
	if prediction < 0 {
		prediction += rangeVal
	} else if prediction >= rangeVal {
		prediction -= rangeVal
	}

	return prediction
}
