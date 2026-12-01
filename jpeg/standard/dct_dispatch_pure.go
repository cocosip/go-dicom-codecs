//go:build !amd64 || purego

package standard

// DCTISlow performs the IJG integer forward DCT on one 8x8 block, reading
// 8 rows of stride bytes from input and writing 64 coefficients to coef in
// natural (row) order.
func DCTISlow(input []byte, stride int, coef []int32) {
	dctISlowScalar(input, stride, coef)
}
