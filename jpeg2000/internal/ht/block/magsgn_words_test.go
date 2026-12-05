package block

import "testing"

// The word pre-pass replaces the byte reader on the vector MagSgn path, so it
// has to reproduce readBits bit for bit, including the all-ones fill that the
// reader synthesises past the end of the segment.
func TestUnstuffWordsMatchesReadBits(t *testing.T) {
	random := uint32(1)
	for length := 0; length <= 128; length++ {
		for _, period := range []int{1, 2, 7, 8, 13, 129} {
			data := make([]byte, length)
			for i := range data {
				random = random*1664525 + 1013904223
				if i%period == 0 {
					data[i] = 0xFF
				} else {
					data[i] = byte(random >> 24)
				}
			}
			// One word past the payload is always read by a field that starts
			// in the last word, and decodeScratchMagSgn appends four fill words.
			count := (length+3)/4 + 4
			words := make([]uint32, count)
			unstuffWords(data, (length+3)/4, words)
			for i := (length + 3) / 4; i < count; i++ {
				words[i] = 0xFFFFFFFF
			}

			dec := NewMagSgnDecoder(data)
			for i := 0; i < count; i++ {
				want, _ := dec.readBits(32)
				if words[i] != uint32(want) {
					t.Fatalf("length=%d period=%d word=%d: got %08x want %08x", length, period, i, words[i], uint32(want))
				}
			}
		}
	}
}
