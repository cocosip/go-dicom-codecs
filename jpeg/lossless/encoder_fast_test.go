package lossless

import "testing"

// BenchmarkEncodeFrame measures the frame encoder directly, without the codec
// wrapper, so hot-loop changes can be compared in isolation.
func BenchmarkEncodeFrame(b *testing.B) {
	cases := []struct {
		name                            string
		width, height, components, bits int
	}{
		{"rgb8_1920x1080", 1920, 1080, 3, 8},
		{"mono16_512x512", 512, 512, 1, 16},
	}
	for _, c := range cases {
		pixels := make([]byte, c.width*c.height*c.components*((c.bits+7)/8))
		x := uint32(1)
		for i := range pixels {
			x = x*1664525 + 1013904223
			pixels[i] = byte(x >> 16)
		}
		b.Run(c.name, func(b *testing.B) {
			b.SetBytes(int64(len(pixels)))
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				if _, err := Encode(pixels, c.width, c.height, c.components, c.bits, 1); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
