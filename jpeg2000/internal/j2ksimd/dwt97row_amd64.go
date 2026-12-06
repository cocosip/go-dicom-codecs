//go:build amd64 && !purego

package j2ksimd

// Forward97Cas0Row applies the cas0 forward 9/7 lifting to one contiguous row:
// the low-pass coefficients replace data[0:sn] and the high-pass coefficients
// replace data[sn:], where sn = (width+1)/2. The kernel splits the row into its
// even and odd samples in tmp, runs the four lifting steps on the two
// contiguous halves in place, and copies the split row back. tmp must hold at
// least len(data) elements and must not alias data. The assembly version is in
// dwt97row_amd64.s.
//
//go:noescape
func Forward97Cas0Row(data, tmp []float32)

// Inverse97Cas0Row applies the cas0 inverse 9/7 lifting to one contiguous row
// that already holds [L | H]. kLow scales the low-pass samples and kHigh the
// high-pass ones; the two engines differ only in kHigh. The reconstruction is
// interleaved into tmp and copied back, so tmp must hold at least len(data)
// elements and must not alias data. The assembly version is in
// dwt97row_amd64.s.
//
//go:noescape
func Inverse97Cas0Row(data, tmp []float32, kLow, kHigh float32)
