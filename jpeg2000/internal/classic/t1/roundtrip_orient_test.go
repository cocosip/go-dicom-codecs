package t1

import (
	"math/rand"
	"testing"
)

func TestRoundTripAllOrientations(t *testing.T) {
	for _, size := range [][2]int{{4, 4}, {8, 8}, {16, 16}, {32, 32}, {64, 64}, {32, 64}} {
		for orient := 0; orient < 4; orient++ {
			for seed := int64(1); seed <= 3; seed++ {
				width, height := size[0], size[1]
				rng := rand.New(rand.NewSource(seed))
				data := make([]int32, width*height)
				for i := range data {
					data[i] = int32(rng.Intn(4096) - 2048)
				}
				maxBitplane := CalculateMaxBitplane(data)
				passes := maxBitplane*3 + 1
				encoder := NewT1Encoder(width, height, 0)
				encoder.SetOrientation(orient)
				encoded, err := encoder.Encode(data, passes, 0)
				if err != nil {
					t.Fatal(err)
				}
				decoder := NewT1Decoder(width, height, 0)
				decoder.SetOrientation(orient)
				if err := decoder.DecodeWithBitplane(encoded, passes, maxBitplane, 0); err != nil {
					t.Fatal(err)
				}
				decoded := decoder.GetData()
				for i := range data {
					if decoded[i] != data[i] {
						t.Fatalf("%dx%d orient=%d seed=%d: coeff %d got %d want %d (encoded %d bytes)",
							width, height, orient, seed, i, decoded[i], data[i], len(encoded))
					}
				}
			}
		}
	}
}
