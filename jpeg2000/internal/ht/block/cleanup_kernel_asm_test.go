package block

import (
	"testing"

	"github.com/cocosip/go-dicom-codecs/jpeg2000/internal/j2ksimd"
)

// The vector kernel has to reproduce the byte-reader path coefficient for
// coefficient, including its zero-length-field sign rule (no sign is taken when
// mn is zero) and the north row it feeds into kappa.
func TestMagSgnKernelMatchesScalar(t *testing.T) {
	if !j2ksimd.HasAVX2() {
		t.Skip("AVX2 kernel is not available on this CPU")
	}
	random := uint32(987654321)
	widths := []int{16, 32, 48, 64, 128, 256}
	heights := []int{2, 4, 6, 16, 32}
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

					kernelOut := make([]uint32, width*height)
					kernelErr := decodeMagSgnGroups(data, scratch, kernelOut, make([]uint32, width+4), width, height, sstr, uint(p), missing+2)

					if (scalarErr != nil) != (kernelErr != nil) {
						t.Fatalf("w=%d h=%d missing=%d: scalar err %v, kernel err %v", width, height, missing, scalarErr, kernelErr)
					}
					if scalarErr != nil {
						continue
					}
					for i := range scalarOut {
						if scalarOut[i] != kernelOut[i] {
							t.Fatalf("w=%d h=%d missing=%d trial=%d: coefficient %d (x=%d y=%d) = %08x, want %08x",
								width, height, missing, trial, i, i%width, i/width, kernelOut[i], scalarOut[i])
						}
					}
				}
			}
		}
	}
}

// modelMagSgn and the kernel must agree as well, so a failure in the test above
// can be attributed to the assembly rather than to the window arithmetic.
func TestMagSgnKernelMatchesModel(t *testing.T) {
	if !j2ksimd.HasAVX2() {
		t.Skip("AVX2 kernel is not available on this CPU")
	}
	random := uint32(24680)
	for _, width := range []int{16, 32, 64, 128} {
		for _, height := range []int{2, 4, 16} {
			for trial := 0; trial < 8; trial++ {
				random = random*1664525 + 7
				size := int(random % 400)
				data := make([]byte, size)
				for i := range data {
					random = random*1664525 + 1013904223
					if random&7 == 0 {
						data[i] = 0xFF
					} else {
						data[i] = byte(random >> 24)
					}
				}
				sstr := scratchStride(width)
				scratch := randomCleanupScratch(&random, width, height, sstr, 4)
				const missing = 20
				const p = 30 - missing

				kernelOut := make([]uint32, width*height)
				if err := decodeMagSgnGroups(data, scratch, kernelOut, make([]uint32, width+4), width, height, sstr, p, missing+2); err != nil {
					t.Fatalf("w=%d h=%d trial=%d: kernel err %v", width, height, trial, err)
				}
				modelOut := make([]uint32, width*height)
				if err := modelMagSgn(data, append([]uint16(nil), scratch...), modelOut, width, height, sstr, p); err != nil {
					t.Fatalf("w=%d h=%d trial=%d: model err %v", width, height, trial, err)
				}
				for i := range modelOut {
					if modelOut[i] != kernelOut[i] {
						scalarOut := make([]uint32, width*height)
						scalarErr := decodeScratchMagSgnReader(data, append([]uint16(nil), scratch...), scalarOut, make([]uint32, width+4), width, height, sstr, p, missing+2)
						t.Fatalf("w=%d h=%d trial=%d: coefficient %d (x=%d y=%d) = %08x, want %08x; scalar=%08x (err %v) scratch=%v words0=%08x",
							width, height, trial, i, i%width, i/width, kernelOut[i], modelOut[i], scalarOut[i], scalarErr,
							scratch[(i/width>>1)*sstr:], data)
					}
				}
			}
		}
	}
}
