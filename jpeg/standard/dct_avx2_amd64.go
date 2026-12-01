//go:build amd64 && !purego

package standard

// dctAVX2 applies the IJG integer forward DCT to one 8x8 block.
// input must point to at least 7*stride+8 bytes and coef to 64 int32 values.
//
//go:noescape
func dctAVX2(input *[64]byte, stride int, coef *[64]int32)
