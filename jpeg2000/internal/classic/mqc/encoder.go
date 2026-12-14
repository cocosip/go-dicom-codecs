package mqc

// MQEncoder implements the MQ arithmetic encoder
// Reference: ISO/IEC 15444-1:2019 Annex C
type MQEncoder struct {
	// Output buffer (index 0 is dummy byte)
	buffer []byte
	start  int
	bp     int

	// State variables
	a  uint32 // Probability interval
	c  uint32 // Code register
	ct int    // Bit counter

	// Contexts
	contexts    [numContextSlots]uint8 // Context states (one per context)
	numContexts int
}

// bypassCtInit marks the raw (bypass) bit counter as uninitialised. The value
// is the signed form of 0xDEADBEEF so it also fits a 32-bit int.
const bypassCtInit = -0x21524111

// NewMQEncoder creates a new MQ encoder
func NewMQEncoder(numContexts int) *MQEncoder {
	mqe := &MQEncoder{
		buffer:      make([]byte, 1, 1024),
		start:       1,
		bp:          0,
		a:           0x8000,
		c:           0,
		ct:          12,
		numContexts: numContexts,
	}

	return mqe
}

// TryEncode resolves the common case - a bit that is the MPS and leaves the
// interval normalised - in the caller's frame. The full Encode is too large for
// the inliner, so a hot call site checks TryEncode first and only pays a call
// when the decision renormalises or exchanges the sub-intervals.
//
// A false result leaves the encoder untouched, so the caller can hand the same
// decision to Encode.
func (mqe *MQEncoder) TryEncode(bit int, contextID int) bool {
	cx := mqe.contexts[contextID&contextSlotMask]
	if bit != int(cx>>7) {
		return false
	}
	qe := uint32(mqEncoderStates[cx]) & 0xFFFF
	a := mqe.a - qe
	if a < 0x8000 {
		return false
	}
	mqe.a = a
	mqe.c += qe
	return true
}

// Encode encodes a single bit using the specified context.
//
// The probability interval, code register, and bit counter live in locals for
// one decision and only go back to the struct when the encoder emits a byte, so
// the hot path stays in registers instead of touching memory seven times.
func (mqe *MQEncoder) Encode(bit int, contextID int) {
	// One bounds check covers both the state read and the state write.
	context := &mqe.contexts[contextID&contextSlotMask]
	cx := *context
	// The packed entry answers every question this decision asks: Qe, and the
	// whole next context byte (state and MPS) for each outcome.
	entry := mqEncoderStates[cx]
	qe := uint32(entry) & 0xFFFF
	a := mqe.a - qe

	// The common decision is an MPS that leaves the interval normalised, so it
	// writes the two state fields and returns without touching the bit counter.
	if bit == int(cx>>7) && a&0x8000 != 0 {
		mqe.a = a
		mqe.c += qe
		return
	}

	// Every other decision renormalises at least once. The interval, code
	// register, and bit counter stay in locals through the renormalisation loop
	// instead of being stored and loaded again per shift.
	c, ct := mqe.c, mqe.ct
	if bit != int(cx>>7) {
		// Encoding LPS (Least Probable Symbol).
		if a < qe {
			c += qe
		} else {
			a = qe
		}
		*context = uint8(entry >> 24)
	} else {
		// Conditional exchange (ISO/IEC 15444-1 C.2.4), then renormalise.
		if a < qe {
			a = qe
		} else {
			c += qe
		}
		*context = uint8(entry >> 16)
	}
	for a < 0x8000 {
		a <<= 1
		c <<= 1
		ct--
		if ct == 0 {
			mqe.a, mqe.c, mqe.ct = a, c, ct
			mqe.Byteout()
			a, c, ct = mqe.a, mqe.c, mqe.ct
		}
	}
	mqe.a, mqe.c, mqe.ct = a, c, ct
}

// Registers returns the interval, code register and bit counter. A pass loop
// that expands the decision inline keeps these in locals and writes them back
// only when it hands control to the encoder (a byte-out or the pass end).
func (mqe *MQEncoder) Registers() (a uint32, c uint32, ct int) {
	return mqe.a, mqe.c, mqe.ct
}

// SetRegisters writes back the registers a pass loop held in locals.
func (mqe *MQEncoder) SetRegisters(a uint32, c uint32, ct int) {
	mqe.a, mqe.c, mqe.ct = a, c, ct
}

// Context returns one context byte for the inline decision.
func (mqe *MQEncoder) Context(contextID int) uint8 {
	return mqe.contexts[contextID&contextSlotMask]
}

// SetContext writes one context byte for the inline decision.
func (mqe *MQEncoder) SetContext(contextID int, state uint8) {
	mqe.contexts[contextID&contextSlotMask] = state
}

// StateEntry returns the packed Qe value and next-context bytes of a context
// byte, the same table the out-of-line decision reads.
func StateEntry(cx uint8) uint64 {
	return mqEncoderStates[cx]
}

// mqEncoderStates packs one context byte's Qe value and both next context bytes
// into a single word, so a decision needs one load: Qe in bits 0-15, the next
// context byte after an MPS decision in bits 16-23, and the next context byte
// after an LPS decision in bits 24-31. A context byte is the state in bits 0-6
// and the MPS in bit 7, so an index covers both.
var mqEncoderStates [256]uint64

func init() {
	for b := 0; b < len(qeTable); b++ {
		for mps := 0; mps < 2; mps++ {
			nextMPS := nmpsTable[b] | uint8(mps)<<7
			nextLPS := nlpsTable[b] | uint8(mps^int(switchTable[b]))<<7
			mqEncoderStates[b|mps<<7] = uint64(qeTable[b]) | uint64(nextMPS)<<16 | uint64(nextLPS)<<24
		}
	}
}

// Byteout emits the pending byte. The caller must have written the registers
// with SetRegisters first; it reads them again afterwards.
func (mqe *MQEncoder) Byteout() {
	if mqe.bp >= len(mqe.buffer) {
		mqe.ensureIndex(mqe.bp)
	}

	if mqe.buffer[mqe.bp] == 0xFF {
		mqe.bp++
		mqe.ensureIndex(mqe.bp)
		mqe.buffer[mqe.bp] = byte(mqe.c >> 20)
		mqe.c &= 0xFFFFF
		mqe.ct = 7
		return
	}

	if (mqe.c & 0x8000000) == 0 {
		mqe.bp++
		mqe.ensureIndex(mqe.bp)
		mqe.buffer[mqe.bp] = byte(mqe.c >> 19)
		mqe.c &= 0x7FFFF
		mqe.ct = 8
		return
	}

	mqe.buffer[mqe.bp]++
	if mqe.buffer[mqe.bp] == 0xFF {
		mqe.c &= 0x7FFFFFF
		mqe.bp++
		mqe.ensureIndex(mqe.bp)
		mqe.buffer[mqe.bp] = byte(mqe.c >> 20)
		mqe.c &= 0xFFFFF
		mqe.ct = 7
		return
	}

	mqe.bp++
	mqe.ensureIndex(mqe.bp)
	mqe.buffer[mqe.bp] = byte(mqe.c >> 19)
	mqe.c &= 0x7FFFF
	mqe.ct = 8
}

// Flush finalizes encoding and returns the encoded data
func (mqe *MQEncoder) Flush() []byte {
	// setbits: fill remaining bits with 1's for flushing
	// Mirror the reference's mqc_setbits()
	tempC := mqe.c + mqe.a
	mqe.c |= 0xFFFF
	if mqe.c >= tempC {
		mqe.c -= 0x8000
	}

	// Output final bytes
	mqe.c <<= uint(mqe.ct)
	mqe.Byteout()
	mqe.c <<= uint(mqe.ct)
	mqe.Byteout()

	// It is forbidden that a coding pass ends with 0xFF
	if mqe.buffer[mqe.bp] != 0xFF {
		mqe.bp++
	}

	if mqe.bp < mqe.start {
		return []byte{}
	}
	return mqe.buffer[mqe.start:mqe.bp]
}

// GetBuffer returns the current output buffer (for layered encoding)
func (mqe *MQEncoder) GetBuffer() []byte {
	if mqe.bp < mqe.start {
		return []byte{}
	}
	return mqe.buffer[mqe.start:mqe.bp]
}

// NumBytes returns the current number of bytes in the output buffer
// This is used for rate tracking in multi-layer encoding (following reference)
func (mqe *MQEncoder) NumBytes() int {
	// The reference points bp one slot before the buffer start, so before the
	// first byte is emitted the difference is -1. Adding the three-byte padding
	// then wraps to a rate of 2, which the packet header records as is.
	return mqe.bp - mqe.start
}

// FlushToOutput flushes the encoder to the output buffer
// This is used for pass termination in multi-layer encoding
func (mqe *MQEncoder) FlushToOutput() {
	// setbits: fill remaining bits with 1's for flushing
	// Mirror the reference's mqc_setbits()
	tempC := mqe.c + mqe.a
	mqe.c |= 0xFFFF
	if mqe.c >= tempC {
		mqe.c -= 0x8000
	}

	// Output final bytes
	mqe.c <<= uint(mqe.ct)
	mqe.Byteout()
	mqe.c <<= uint(mqe.ct)
	mqe.Byteout()

	// It is forbidden that a coding pass ends with 0xFF
	if mqe.buffer[mqe.bp] != 0xFF {
		mqe.bp++
	}
}

// ErtermEnc performs predictable termination (PTERM) flush.
func (mqe *MQEncoder) ErtermEnc() {
	k := 11 - mqe.ct + 1
	for k > 0 {
		mqe.c <<= uint(mqe.ct)
		mqe.ct = 0
		mqe.Byteout()
		k -= mqe.ct
	}
	if mqe.buffer[mqe.bp] != 0xFF {
		mqe.Byteout()
	}
}

// BypassInitEnc initializes RAW (bypass) encoding.
func (mqe *MQEncoder) BypassInitEnc() {
	mqe.c = 0
	mqe.ct = bypassCtInit
}

// BypassEncode encodes a bit in RAW (bypass) mode.
func (mqe *MQEncoder) BypassEncode(bit int) {
	if mqe.ct == bypassCtInit {
		mqe.ct = 8
	}
	mqe.ct--
	mqe.c += uint32(bit) << uint(mqe.ct)
	if mqe.ct == 0 {
		if mqe.bp >= len(mqe.buffer) {
			mqe.ensureIndex(mqe.bp)
		}
		mqe.buffer[mqe.bp] = byte(mqe.c)
		mqe.ct = 8
		if mqe.buffer[mqe.bp] == 0xFF {
			mqe.ct = 7
		}
		mqe.bp++
		mqe.c = 0
	}
}

// BypassExtraBytes returns the extra bytes for a non-terminating RAW pass.
func (mqe *MQEncoder) BypassExtraBytes(erterm bool) int {
	if mqe.ct < 7 {
		return 1
	}
	if mqe.ct == 7 && (erterm || (mqe.bp > 0 && mqe.buffer[mqe.bp-1] != 0xFF)) {
		return 1
	}
	return 0
}

// BypassFlushEnc flushes RAW (bypass) encoding with optional ERTERM behavior.
func (mqe *MQEncoder) BypassFlushEnc(erterm bool) {
	if mqe.ct < 7 || (mqe.ct == 7 && (erterm || (mqe.bp > 0 && mqe.buffer[mqe.bp-1] != 0xFF))) {
		bitValue := 0
		for mqe.ct > 0 {
			mqe.ct--
			mqe.c += uint32(bitValue) << uint(mqe.ct)
			if bitValue == 0 {
				bitValue = 1
			} else {
				bitValue = 0
			}
		}
		if mqe.bp >= len(mqe.buffer) {
			mqe.ensureIndex(mqe.bp)
		}
		mqe.buffer[mqe.bp] = byte(mqe.c)
		mqe.bp++
	} else if mqe.ct == 7 && mqe.bp > 0 && mqe.buffer[mqe.bp-1] == 0xFF {
		if !erterm {
			mqe.bp--
		}
	} else if mqe.ct == 8 && !erterm && mqe.bp > 1 && mqe.buffer[mqe.bp-1] == 0x7F && mqe.buffer[mqe.bp-2] == 0xFF {
		mqe.bp -= 2
	}
}

// Reset resets the encoder state
func (mqe *MQEncoder) Reset() {
	mqe.buffer = make([]byte, 1, 1024)
	mqe.start = 1
	mqe.bp = 0
	mqe.a = 0x8000
	mqe.c = 0
	mqe.ct = 12
}

// SegmarkEnc emits the SEGSYM marker in MQ mode.
func (mqe *MQEncoder) SegmarkEnc() {
	for i := 1; i < 5; i++ {
		mqe.Encode(i%2, 18)
	}
}

// ResetContext resets a context to initial state
func (mqe *MQEncoder) ResetContext(contextID int) {
	mqe.contexts[contextID&contextSlotMask] = 0
}

// ResetContexts resets all contexts to initial state
func (mqe *MQEncoder) ResetContexts() {
	clear(mqe.contexts[:mqe.numContexts])
}

// GetContextState returns the current state of a context
func (mqe *MQEncoder) GetContextState(contextID int) uint8 {
	return mqe.contexts[contextID&contextSlotMask]
}

// SetContextState sets the state of a context
func (mqe *MQEncoder) SetContextState(contextID int, state uint8) {
	mqe.contexts[contextID&contextSlotMask] = state
}

// RestartInitEnc reinitializes MQC state after a terminated pass.
// Mirrors reference mqc_restart_init_enc().
func (mqe *MQEncoder) RestartInitEnc() {
	mqe.a = 0x8000
	mqe.c = 0
	mqe.ct = 12
	if mqe.bp > mqe.start-1 {
		mqe.bp--
	}
	if mqe.bp >= 0 && mqe.bp < len(mqe.buffer) && mqe.buffer[mqe.bp] == 0xFF {
		mqe.ct = 13
	}
}

func (mqe *MQEncoder) ensureIndex(idx int) {
	if idx < len(mqe.buffer) {
		return
	}
	needed := idx + 1
	if needed <= cap(mqe.buffer) {
		mqe.buffer = mqe.buffer[:needed]
		return
	}
	newCap := cap(mqe.buffer) * 2
	if newCap < needed {
		newCap = needed
	}
	newBuf := make([]byte, needed, newCap)
	copy(newBuf, mqe.buffer)
	mqe.buffer = newBuf
}
