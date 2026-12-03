package standard

// LosslessDecoder decodes JPEG lossless difference values with a combined
// 12-bit lookup that resolves both the Huffman symbol and its amplitude in one
// probe. Codes that do not fit fall back to the general path.
type LosslessDecoder struct {
	d        *HuffmanDecoder
	tables   [3]*HuffmanTable
	full     [3][]uint32
	combined int
}

// NewLosslessDecoder prepares combined lookup tables for the component tables.
// components must be 1 or 3.
func NewLosslessDecoder(d *HuffmanDecoder, tables [3]*HuffmanTable, components int) *LosslessDecoder {
	ld := &LosslessDecoder{d: d, tables: tables, combined: components}
	for i := 0; i < components; i++ {
		ld.full[i] = buildCombinedLookup(tables[i])
	}
	return ld
}

// buildCombinedLookup resolves symbol and amplitude for every 12-bit prefix.
// Entry layout: low 16 bits hold the consumed bit count, high 16 bits the
// sign-extended difference. Zero marks a prefix that needs the general path.
func buildCombinedLookup(table *HuffmanTable) []uint32 {
	full := make([]uint32, 4096)
	for prefix := 0; prefix < 4096; prefix++ {
		entry := table.lookupTable[uint32(prefix>>2)]
		if entry < 0 {
			continue
		}
		length := int(entry >> 8)
		category := int(entry & 0xFF)
		if category == 16 || length+category > 12 {
			continue
		}
		amplitude := (prefix >> uint(12-length-category&63)) & ((1 << uint(category&63)) - 1)
		value := amplitude
		if category > 0 && value < 1<<uint(category-1&63) {
			value += (-1 << uint(category&63)) + 1
		}
		full[prefix] = uint32(length+category) | uint32(uint16(value))<<16
	}
	return full
}

// Decode fills dst with the next lossless difference values, cycling through
// the component tables.
func (l *LosslessDecoder) Decode(dst []int32) error {
	d := l.d
	data := d.data
	bits := d.bits
	nBits := d.nBits
	pos := d.pos

	if l.combined == 1 {
		lookup := l.full[0]
		for i := 0; i < len(dst); i++ {
			if nBits < 16 {
				if pos+4 <= len(data) && data[pos] != 0xFF && data[pos+1] != 0xFF &&
					data[pos+2] != 0xFF && data[pos+3] != 0xFF {
					bits = bits<<32 |
						uint64(data[pos])<<24 | uint64(data[pos+1])<<16 |
						uint64(data[pos+2])<<8 | uint64(data[pos+3])
					nBits += 32
					pos += 4
				} else {
					d.bits, d.nBits, d.pos = bits, nBits, pos
					d.refill(16)
					bits, nBits, pos = d.bits, d.nBits, d.pos
				}
			}
			if nBits < 12 {
				d.bits, d.nBits, d.pos = bits, nBits, pos
				for ; i < len(dst); i++ {
					value, err := d.DecodeLossless(l.tables[0])
					if err != nil {
						return err
					}
					dst[i] = int32(value)
				}
				return nil
			}
			entry := lookup[(bits>>uint(nBits-12&63))&0xFFF]
			if entry != 0 {
				nBits -= int(entry & 0xFFFF)
				dst[i] = int32(int16(uint16(entry >> 16)))
				continue
			}
			d.bits, d.nBits, d.pos = bits, nBits, pos
			value, err := d.DecodeLossless(l.tables[0])
			if err != nil {
				return err
			}
			bits, nBits, pos = d.bits, d.nBits, d.pos
			dst[i] = int32(value)
		}
		d.bits, d.nBits, d.pos = bits, nBits, pos
		return nil
	}

	comp := 0
	full := &l.full

	for i := 0; i < len(dst); i++ {
		if nBits < 16 {
			if pos+4 <= len(data) && data[pos] != 0xFF && data[pos+1] != 0xFF &&
				data[pos+2] != 0xFF && data[pos+3] != 0xFF {
				bits = bits<<32 |
					uint64(data[pos])<<24 | uint64(data[pos+1])<<16 |
					uint64(data[pos+2])<<8 | uint64(data[pos+3])
				nBits += 32
				pos += 4
			} else {
				d.bits, d.nBits, d.pos = bits, nBits, pos
				d.refill(16)
				bits, nBits, pos = d.bits, d.nBits, d.pos
			}
		}
		if nBits < 12 {
			d.bits, d.nBits, d.pos = bits, nBits, pos
			for ; i < len(dst); i++ {
				value, err := d.DecodeLossless(l.tables[comp])
				if err != nil {
					return err
				}
				dst[i] = int32(value)
				comp++
				if comp == l.combined {
					comp = 0
				}
			}
			return nil
		}

		entry := (*full)[comp][(bits>>uint(nBits-12&63))&0xFFF]
		if entry != 0 {
			nBits -= int(entry & 0xFFFF)
			dst[i] = int32(int16(uint16(entry >> 16)))
			comp++
			if comp == l.combined {
				comp = 0
			}
			continue
		}

		// Long code or amplitude that does not fit: decode it step by step.
		table := l.tables[comp]
		comp++
		if comp == l.combined {
			comp = 0
		}
		d.bits, d.nBits, d.pos = bits, nBits, pos
		value, err := d.DecodeLossless(table)
		if err != nil {
			return err
		}
		bits, nBits, pos = d.bits, d.nBits, d.pos
		dst[i] = int32(value)
	}

	d.bits, d.nBits, d.pos = bits, nBits, pos
	return nil
}
