package standard

// BuildACLookup prepares the combined AC lookup used by DecodeBlock. It
// resolves run/size and the amplitude in a single 12-bit probe for symbols
// whose code and amplitude fit; end-of-block, zero runs and long values keep
// using the general path.
func (h *HuffmanTable) BuildACLookup() {
	lookup := make([]uint32, 4096)
	for prefix := 0; prefix < 4096; prefix++ {
		entry := h.lookupTable[prefix>>2]
		if entry < 0 {
			continue
		}
		length := int(entry >> 8)
		symbol := int(entry & 0xFF)
		run := symbol >> 4
		size := symbol & 0x0F
		if size == 0 || length+size > 12 {
			continue
		}
		amplitude := (prefix >> uint(12-length-size&63)) & ((1 << uint(size&63)) - 1)
		value := amplitude
		if value < 1<<uint(size-1&63) {
			value += (-1 << uint(size&63)) + 1
		}
		lookup[prefix] = uint32(length+size) |
			uint32(run)<<8 | uint32(size)<<12 | uint32(uint16(value))<<16
	}
	h.acLookup = lookup
}
