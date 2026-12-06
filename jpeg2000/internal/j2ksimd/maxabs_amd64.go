//go:build amd64 && !purego

package j2ksimd

// maxAbs8 reduces eight samples per iteration to the largest absolute value.
// The assembly version is in fillwords_amd64.s.
//
//go:noescape
func maxAbs8(data []int32, out *int32)

// MaxAbs returns the largest absolute value in data. The most negative int32
// has no positive absolute value, so it never raises the result; the signed lane
// reduction in the kernel leaves it out exactly as the straight-line form does.
func MaxAbs(data []int32) int32 {
	var m int32
	cut := len(data) &^ 7
	if cut > 0 && hasAVX2 {
		maxAbs8(data[:cut], &m)
	} else {
		cut = 0
	}
	for _, v := range data[cut:] {
		if v < 0 {
			v = -v
		}
		if v > m {
			m = v
		}
	}
	return m
}
