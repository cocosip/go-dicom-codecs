package mqc

import (
	"encoding/binary"
	"math/bits"
)

// mqDecoderStates packs, for every byte-packed context state, the Qe interval
// in bits 0..15, the MPS in bit 16, the next state for an MPS decision in bits
// 17..24, and the next state for an LPS decision in bits 25..32.
var mqDecoderStates [256]uint64

func init() {
	for b := 0; b < 256; b++ {
		state := b & 0x7F
		if state >= len(qeTable) {
			continue
		}
		mps := uint8(b >> 7)
		nextMPS := nmpsTable[state] | mps<<7
		nextLPS := nlpsTable[state] | (mps^switchTable[state])<<7
		mqDecoderStates[b] = uint64(qeTable[state]) | uint64(mps)<<16 | uint64(nextMPS)<<17 | uint64(nextLPS)<<25
	}
}

// MQ Arithmetic Decoder for JPEG 2000
// Reference: ISO/IEC 15444-1:2019 Annex C
// Based on the MQ-coder (multiplication-free, table-driven arithmetic coder)

// numContextSlots is the context storage of the MQ coders. JPEG 2000 uses 19
// contexts, but the index is masked into this range so the per-decision context
// access carries no bounds check: a mask gives the compiler a provable bound, a
// slice length does not. Callers must not ask for more than numContextSlots.
const (
	numContextSlots = 256
	contextSlotMask = numContextSlots - 1
)

// MQDecoder implements the MQ arithmetic decoder
type MQDecoder struct {
	// Input data
	data    []byte
	bp      int // Current byte position (points to last read byte)
	dataLen int // Original data length (without sentinel)

	// State variables
	a  uint32 // Probability interval
	c  uint64 // Code register, with the fractional part at bit 48
	ct int    // Bit counter

	// Contexts
	contexts    [numContextSlots]uint8 // Context states (one per context)
	numContexts int
}

// NewMQDecoder creates a new MQ decoder
func NewMQDecoder(data []byte, numContexts int) *MQDecoder {
	// Append 0xFF 0xFF sentinel marker to end of data
	// This acts as an artificial marker to stop bytein routines
	// Reference: OpenJPEG opj_mqc_init_dec_common
	dataWithSentinel := make([]byte, len(data)+2)
	copy(dataWithSentinel, data)
	dataWithSentinel[len(data)] = 0xFF
	dataWithSentinel[len(data)+1] = 0xFF

	mqc := &MQDecoder{
		data:        dataWithSentinel,
		bp:          0,
		dataLen:     len(data),
		a:           0x8000,
		c:           0,
		ct:          0,
		numContexts: numContexts,
	}

	// Initialize decoder
	mqc.init()

	return mqc
}

// NewRawDecoder creates a new RAW (bypass) decoder.
func NewRawDecoder(data []byte) *MQDecoder {
	dataWithSentinel := make([]byte, len(data)+2)
	copy(dataWithSentinel, data)
	dataWithSentinel[len(data)] = 0xFF
	dataWithSentinel[len(data)+1] = 0xFF

	mqc := &MQDecoder{
		data:    dataWithSentinel,
		bp:      0,
		dataLen: len(data),
		a:       0,
		c:       0,
		ct:      0,
	}

	return mqc
}

// SetData updates the decoder's data buffer while preserving contexts
// This is used for lossy TERMALL mode where contexts should be maintained across passes
func (mqc *MQDecoder) SetData(data []byte) {
	// Append sentinel marker
	dataWithSentinel := make([]byte, len(data)+2)
	copy(dataWithSentinel, data)
	dataWithSentinel[len(data)] = 0xFF
	dataWithSentinel[len(data)+1] = 0xFF

	// Update data and reset position
	mqc.data = dataWithSentinel
	mqc.bp = 0
	mqc.dataLen = len(data)

	// Reset decoder state registers but keep contexts
	mqc.a = 0x8000
	mqc.c = 0
	mqc.ct = 0

	// Reinitialize decoder with new data
	mqc.init()
}

// NewMQDecoderWithContexts creates a new MQ decoder with inherited contexts from previous decoder
// This is the correct approach for TERMALL mode: each pass gets a fresh decoder initialization
// but contexts can be preserved (lossy) or reset (lossless)
func NewMQDecoderWithContexts(data []byte, prevContexts []uint8) *MQDecoder {
	// Append sentinel marker
	dataWithSentinel := make([]byte, len(data)+2)
	copy(dataWithSentinel, data)
	dataWithSentinel[len(data)] = 0xFF
	dataWithSentinel[len(data)+1] = 0xFF

	mqc := &MQDecoder{
		data:        dataWithSentinel,
		bp:          0,
		dataLen:     len(data),
		a:           0x8000,
		c:           0,
		ct:          0,
		numContexts: len(prevContexts),
	}

	// Copy contexts from previous decoder
	copy(mqc.contexts[:], prevContexts)

	// Initialize decoder
	mqc.init()

	return mqc
}

// GetContexts returns a copy of the current context states
// Used to preserve contexts across TERMALL pass boundaries
func (mqc *MQDecoder) GetContexts() []uint8 {
	contexts := make([]uint8, mqc.numContexts)
	copy(contexts, mqc.contexts[:])
	return contexts
}

// init initializes the decoder
func (mqc *MQDecoder) init() {
	// Implements ISO 15444-1 C.3.5 Initialization of the decoder (INITDEC)
	if mqc.dataLen == 0 {
		mqc.c = 0xFF << 48
	} else {
		mqc.c = uint64(mqc.data[0]) << 48
	}
	mqc.bytein()
	mqc.c <<= 7
	mqc.ct -= 7
	mqc.a = 0x8000
}

// RawInit reinitializes the decoder for RAW (bypass) decoding.
func (mqc *MQDecoder) RawInit(data []byte) {
	dataWithSentinel := make([]byte, len(data)+2)
	copy(dataWithSentinel, data)
	dataWithSentinel[len(data)] = 0xFF
	dataWithSentinel[len(data)+1] = 0xFF

	mqc.data = dataWithSentinel
	mqc.bp = 0
	mqc.dataLen = len(data)
	mqc.a = 0
	mqc.c = 0
	mqc.ct = 0
}

// TryDecode resolves a decision that leaves the interval normalised, which is
// most of them, and returns notHandled otherwise. It only writes the coder state
// once the decision is known to be complete, so a notHandled result leaves the
// coder untouched for Decode to finish.
//
// This exists because the full Decode is too large for the inliner: at a hot
// call site the caller can keep this common case in its own frame and only pay
// a call on the renormalising minority.
func (mqc *MQDecoder) TryDecode(contextID int) int {
	s := mqDecoderStates[mqc.contexts[contextID&contextSlotMask]]
	qe := uint32(uint16(s))
	c := mqc.c
	if c < uint64(qe)<<48 {
		return notHandled
	}
	a := mqc.a - qe
	if a < 0x8000 {
		return notHandled
	}
	mqc.c = c - uint64(qe)<<48
	mqc.a = a
	return int(s>>16) & 1
}

// notHandled is the TryDecode result that means Decode must resolve the
// decision.
const notHandled = -1

// Decode decodes a single bit using the specified context
//
// Performance notes:
// - Hot path function - called millions of times during decoding
// - Table-driven (no branches in probability lookup)
// - Multiplication-free arithmetic (shifts and adds only)
// - Context state maintained in single byte (compact)
// - Typical performance: ~10-20ns per bit on modern CPUs
// - Optimization: inline candidate, branch prediction important
func (mqc *MQDecoder) Decode(contextID int) int {
	// The packed state answers the four questions a decision needs with one
	// load: the Qe interval, the MPS, and both next byte-states.
	context := &mqc.contexts[contextID&contextSlotMask]
	s := mqDecoderStates[*context]
	qe := uint32(uint16(s))
	mps := int(s>>16) & 1
	a := mqc.a - qe

	// c below Qe<<48 means the LPS sub-interval won this decision.
	if mqc.c < uint64(qe)<<48 {
		mqc.a = qe
		if a < qe {
			*context = uint8(s >> 17)
			mqc.renormd()
			return mps
		}
		*context = uint8(s >> 25)
		mqc.renormd()
		return mps ^ 1
	}

	mqc.c -= uint64(qe) << 48
	if a >= 0x8000 {
		// The MPS interval stays normalised, so the state and the context do not
		// move and no byte can enter.
		mqc.a = a
		return mps
	}
	mqc.a = a
	if a < qe {
		*context = uint8(s >> 25)
		mqc.renormd()
		return mps ^ 1
	}
	*context = uint8(s >> 17)
	mqc.renormd()
	return mps
}

// renormd renormalises the code register, refilling it when the pending bits
// run out.
func (mqc *MQDecoder) renormd() {
	// a is in (0, 0x8000) here, so the leading zeros number bounds the shift to
	// 1..15; masking it lets the compiler drop the shift-count guard.
	shift := (bits.LeadingZeros32(mqc.a) - 16) & 31
	mqc.a <<= shift
	if available := mqc.ct - shift; available >= 0 {
		mqc.c <<= shift
		mqc.ct = available
		return
	}
	mqc.refill(shift)
}

// refill shifts in the pending bits and pulls one more byte until the shift is
// covered.
func (mqc *MQDecoder) refill(shift int) int {
	remaining := shift
	for remaining > mqc.ct {
		mqc.c <<= uint(mqc.ct) & 63
		remaining -= mqc.ct
		mqc.bytein()
	}
	mqc.c <<= uint(remaining) & 63
	mqc.ct -= remaining
	return remaining
}

// bytein pulls the next byte into the code register. Four ordinary bytes enter
// at once when no 0xFF byte is pending, which keeps the common path to one
// refill per four decisions.
// Reference: OpenJPEG opj_mqc_bytein_macro
func (mqc *MQDecoder) bytein() {
	if mqc.data[mqc.bp] != 0xFF && mqc.bp+4 < len(mqc.data) {
		word := binary.BigEndian.Uint32(mqc.data[mqc.bp+1 : mqc.bp+5])
		// A nonzero result means one of the four bytes is 0xFF, which only the
		// slow path knows how to stuff. This is the standard SWAR test: the
		// complement turns it into "some byte is zero", and the subtraction's
		// borrows stay masked out by the bytes' own high bits. The parentheses
		// matter, because & binds tighter than -.
		if (^word-0x01010101)&word&0x80808080 == 0 {
			mqc.c += uint64(word) << 16
			mqc.bp += 4
			mqc.ct = 32
			return
		}
	}
	next := mqc.data[mqc.bp+1]
	if mqc.data[mqc.bp] == 0xFF {
		if next > 0x8F {
			mqc.c += 0xFF << 40
			mqc.ct = 8
			return
		}
		mqc.bp++
		mqc.c += uint64(next) << 41
		mqc.ct = 7
		return
	}
	mqc.bp++
	mqc.c += uint64(next) << 40
	mqc.ct = 8
}

// RawDecode decodes a single bit using RAW (bypass) decoding.
func (mqc *MQDecoder) RawDecode() int {
	if mqc.ct == 0 {
		if mqc.c == 0xFF {
			next := mqc.data[mqc.bp]
			if next > 0x8F {
				mqc.c = 0xFF
				mqc.ct = 8
			} else {
				mqc.c = uint64(next)
				mqc.bp++
				mqc.ct = 7
			}
		} else {
			mqc.c = uint64(mqc.data[mqc.bp])
			mqc.bp++
			mqc.ct = 8
		}
	}
	mqc.ct--
	return int((mqc.c >> (uint(mqc.ct) & 63)) & 0x01)
}

// ResetContext resets a context to initial state
func (mqc *MQDecoder) ResetContext(contextID int) {
	mqc.contexts[contextID&contextSlotMask] = 0
}

// ResetContexts resets all contexts to initial state
func (mqc *MQDecoder) ResetContexts() {
	clear(mqc.contexts[:mqc.numContexts])
}

// ReinitAfterTermination reinitializes the decoder state after a terminated pass
// This is used in TERMALL mode where each pass is independently terminated
// Simply resets the MQC state variables - the decoder will naturally continue
// reading from the current position in the bitstream
func (mqc *MQDecoder) ReinitAfterTermination() {
	// Reset MQC state variables to initial values
	// The probability interval and code register are reset
	mqc.a = 0x8000
	mqc.c = 0
	mqc.ct = 0
	// Note: We do NOT reset bp - decoder continues from current position
}

// GetContextState returns the current state of a context
func (mqc *MQDecoder) GetContextState(contextID int) uint8 {
	return mqc.contexts[contextID&contextSlotMask]
}

// SetContextState sets the state of a context
func (mqc *MQDecoder) SetContextState(contextID int, state uint8) {
	mqc.contexts[contextID&contextSlotMask] = state
}

// MQ-coder state tables
// Reference: ISO/IEC 15444-1:2019 Table C.2

// qeTable - Qe values for each state
var qeTable = [47]uint32{
	0x5601, 0x3401, 0x1801, 0x0AC1, 0x0521, 0x0221, 0x5601, 0x5401,
	0x4801, 0x3801, 0x3001, 0x2401, 0x1C01, 0x1601, 0x5601, 0x5401,
	0x5101, 0x4801, 0x3801, 0x3401, 0x3001, 0x2801, 0x2401, 0x2201,
	0x1C01, 0x1801, 0x1601, 0x1401, 0x1201, 0x1101, 0x0AC1, 0x09C1,
	0x08A1, 0x0521, 0x0441, 0x02A1, 0x0221, 0x0141, 0x0111, 0x0085,
	0x0049, 0x0025, 0x0015, 0x0009, 0x0005, 0x0001, 0x5601,
}

// nmpsTable - Next state for MPS
var nmpsTable = [47]uint8{
	1, 2, 3, 4, 5, 38, 7, 8,
	9, 10, 11, 12, 13, 29, 15, 16,
	17, 18, 19, 20, 21, 22, 23, 24,
	25, 26, 27, 28, 29, 30, 31, 32,
	33, 34, 35, 36, 37, 38, 39, 40,
	41, 42, 43, 44, 45, 45, 46,
}

// nlpsTable - Next state for LPS
var nlpsTable = [47]uint8{
	1, 6, 9, 12, 29, 33, 6, 14,
	14, 14, 17, 18, 20, 21, 14, 14,
	15, 16, 17, 18, 19, 19, 20, 21,
	22, 23, 24, 25, 26, 27, 28, 29,
	30, 31, 32, 33, 34, 35, 36, 37,
	38, 39, 40, 41, 42, 43, 46,
}

// switchTable - MPS/LPS switch indicator
var switchTable = [47]uint8{
	1, 0, 0, 0, 0, 0, 1, 0,
	0, 0, 0, 0, 0, 0, 1, 0,
	0, 0, 0, 0, 0, 0, 0, 0,
	0, 0, 0, 0, 0, 0, 0, 0,
	0, 0, 0, 0, 0, 0, 0, 0,
	0, 0, 0, 0, 0, 0, 0,
}

// GetQeTable returns the Qe probability estimation table for validation
func GetQeTable() [47]uint32 {
	return qeTable
}

// GetNmpsTable returns the NMPS state transition table for validation
func GetNmpsTable() [47]uint8 {
	return nmpsTable
}

// GetNlpsTable returns the NLPS state transition table for validation
func GetNlpsTable() [47]uint8 {
	return nlpsTable
}

// GetSwitchTable returns the MPS/LPS switch table for validation
func GetSwitchTable() [47]uint8 {
	return switchTable
}
