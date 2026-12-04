//go:build !amd64 || purego

package standard

func idct12AVX2Available() bool { return false }

func idct12AVX2Block(coef []int32, out []uint16, stride int) {
	IDCT12ISlow(coef, out, stride)
}
