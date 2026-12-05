package block

import (
	"fmt"
	"math/bits"
	"testing"
)

// modelMagSgn is a lane-by-lane transcription of the eight-quad vector kernel:
// it reads fields from the pre-unstuffed 32-bit payload words through a
// four-byte window, takes the quad's field starts from an eight-lane prefix sum
// of the field widths, and keeps the north magnitude row in the vector layout.
// It exists to pin the kernel's arithmetic against decodeScratchMagSgn before
// any assembly is compared, and to localise a mismatch afterwards.
func modelMagSgn(magsgnData []byte, scratch []uint16, out []uint32, width, height, sstr, p int) error {
	return modelMagSgnNorth(magsgnData, scratch, out, nil, width, height, sstr, p)
}

func modelMagSgnNorth(magsgnData []byte, scratch []uint16, out []uint32, northOut []uint32, width, height, sstr, p int) error {
	limit := uint32(32 - p)
	wordCount := (len(magsgnData) + 3) / 4
	if wordCount > width*height {
		wordCount = width * height
	}
	words := make([]uint32, wordCount+4)
	unstuffWords(magsgnData, wordCount, words)
	for i := wordCount; i < len(words); i++ {
		words[i] = 0xFFFFFFFF
	}
	end := wordCount * 4
	windowAt := func(bit uint32) uint32 {
		off := int(bit >> 3)
		if off > end {
			off = end
		}
		lo := words[off/4] >> uint(off%4*8)
		if off%4 != 0 {
			lo |= words[off/4+1] << uint(32-off%4*8)
		}
		return lo >> (bit & 7)
	}
	north := make([]uint32, width+4)
	position := uint32(0)
	for y := 0; y < height; y += 2 {
		rowStart := (y >> 1) * sstr
		carry := uint32(0)
		for q := 0; q < width/2; q += 8 {
			var info, rho, u [8]uint32
			for l := 0; l < 8; l++ {
				i := rowStart + 2*(q+l)
				info[l] = uint32(scratch[i]) | uint32(scratch[i+1])<<16
				rho[l] = info[l] & 0xF0
				u[l] = info[l] >> 16
			}
			if y != 0 {
				for l := 0; l < 8; l++ {
					half := (north[q+l] | north[q+l+1]) >> 1
					if half < 1 {
						half = 1
					}
					exact := half
					if half>>24 != 0 {
						exact = half &^ 0xFF
					}
					sel := uint32(1)
					if rho[l]&(rho[l]-1) != 0 {
						sel = uint32(bits.Len32(exact))
					}
					u[l] += sel
				}
			}
			for l := 0; l < 8; l++ {
				if u[l] > limit {
					return fmt.Errorf("HTJ2K U_q=%d exceeds missing_msbs+2=%d", u[l], limit)
				}
			}
			var widths [4][8]uint32
			var sig [4][8]uint32
			for i := 0; i < 4; i++ {
				for l := 0; l < 8; l++ {
					if rho[l]&(0x10<<uint(i)) != 0 {
						sig[i][l] = 0xFFFFFFFF
					}
					embed := (info[l] >> uint(12+i)) & 1
					widths[i][l] = sig[i][l] & (u[l] - embed)
				}
			}
			var starts [8]uint32
			for l := 0; l < 8; l++ {
				starts[l] = position
				position += widths[0][l] + widths[1][l] + widths[2][l] + widths[3][l]
			}
			var samples, vn [4][8]uint32
			for i := 0; i < 4; i++ {
				for l := 0; l < 8; l++ {
					raw := windowAt(starts[l])
					starts[l] += widths[i][l]
					lead := ((info[l] << uint(23-i)) >> 31) * 0xFFFFFFFF
					power := uint32(1) << widths[i][l]
					mask := power - 1
					low := raw & mask
					mag := 1 | low | (lead & power)
					vn[i][l] = mag & sig[i][l]
					samples[i][l] = sig[i][l] & ((low << 31) | ((mag + 2) << uint(p-1)))
				}
			}
			left := [8]uint32{carry, vn[3][0], vn[3][1], vn[3][2], vn[3][3], vn[3][4], vn[3][5], vn[3][6]}
			carry = vn[3][7]
			for l := 0; l < 8; l++ {
				north[q+l] = left[l] | vn[1][l]
				x := 2 * (q + l)
				out[y*width+x] = samples[0][l]
				out[y*width+x+1] = samples[2][l]
				out[(y+1)*width+x] = samples[1][l]
				out[(y+1)*width+x+1] = samples[3][l]
			}
		}
		north[width/2] = carry
	}
	if northOut != nil {
		copy(northOut, north)
	}
	return nil
}

// randomCleanupScratch fills one block's [inf, U] scratch with plausible VLC
// tuples: rho, E1, EK and U all inside the ranges the cleanup pass can emit.
func randomCleanupScratch(random *uint32, width, height, sstr, maxU int) []uint16 {
	next := func() uint32 {
		*random = *random*1664525 + 1013904223
		return *random >> 8
	}
	scratch := make([]uint16, sstr*((height+1)/2+1)+8)
	for y := 0; y < height; y += 2 {
		sp := (y >> 1) * sstr
		for x := 0; x < width; x += 4 {
			if x >= width {
				break
			}
			// Two quad pairs: inf at +0 and +2, U at +1 and +3.
			for q := 0; q < 4; q += 2 {
				if x+q/2 >= width {
					scratch[sp+q] = 0
					scratch[sp+q+1] = 1
					continue
				}
				// Dense tuples so most samples read a nonzero field.
				inf := next() & 0xF0E0
				if next()&1 == 0 {
					inf |= 0xF0
				}
				scratch[sp+q] = uint16(inf)
				scratch[sp+q+1] = uint16(1 + next()%uint32(maxU))
			}
			sp += 4
		}
	}
	return scratch
}

// testMagSgnPaths decodes one synthetic block with the byte reader and with
// decode against the pre-unstuffed payload words, and requires identical
// output and identical acceptance.
func TestModelMagSgnMatchesScalar(t *testing.T) {
	random := uint32(12345)
	widths := []int{16, 32, 48, 64, 128}
	heights := []int{2, 4, 6, 16}
	for _, width := range widths {
		for _, height := range heights {
			for _, missing := range []int{0, 4, 11, 20, 23} {
				p := 30 - missing
				maxU := (missing + 2) / 2
				if maxU < 1 {
					maxU = 1
				}
				for trial := 0; trial < 6; trial++ {
					random = random*1664525 + uint32(trial+1)
					size := int(random % 64)
					if trial >= 4 {
						// Long enough that most fields read real payload bits
						// instead of the all-ones fill past the segment.
						size += 600
					}
					data := make([]byte, size)
					for i := range data {
						random = random*1664525 + 1013904223
						if random&3 == 0 {
							data[i] = 0xFF
						} else {
							data[i] = byte(random >> 24)
						}
					}
					sstr := scratchStride(width)
					scratch := randomCleanupScratch(&random, width, height, sstr, maxU)

					scalarOut := make([]uint32, width*height)
					scalarErr := decodeScratchMagSgnReader(data, scratch, scalarOut, make([]uint32, width+4), width, height, sstr, uint(p), missing+2)

					modelScratch := append([]uint16(nil), scratch...)
					modelOut := make([]uint32, width*height)
					modelErr := modelMagSgn(data, modelScratch, modelOut, width, height, sstr, p)

					if (scalarErr != nil) != (modelErr != nil) {
						t.Fatalf("w=%d h=%d missing=%d: scalar err %v, model err %v", width, height, missing, scalarErr, modelErr)
					}
					if scalarErr != nil {
						continue
					}
					for i := range scalarOut {
						if scalarOut[i] != modelOut[i] {
							t.Fatalf("w=%d h=%d missing=%d trial=%d: coefficient %d = %08x, want %08x",
								width, height, missing, trial, i, modelOut[i], scalarOut[i])
						}
					}
				}
			}
		}
	}
}
