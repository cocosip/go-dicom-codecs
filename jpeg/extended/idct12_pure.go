//go:build !amd64 || purego

package extended

func idct12AVX2Available() bool { return false }

func idct12AVX2(coef []int32, dst []byte, rowOffset, rowStride int) {
	idct12PlaneBlock(coef, dst, rowOffset, rowStride, 8, 8)
}
