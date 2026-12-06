//go:build amd64 && !purego

package j2ksimd

// Forward53Cas0Row is the AVX2 form of the cas0 forward 5/3 lifting over a
// whole contiguous row: the low-pass coefficients replace data[0:sn] and the
// high-pass coefficients replace data[sn:], where sn = (width+1)/2. tmp is
// caller scratch of at least len(data) elements, distinct from data. It runs
// the arithmetic of the even branch of the scalar line transform lane for lane,
// so every width, including the two-sample row, produces the same
// coefficients. The assembly version is in fwd53row_amd64.s.
//
//go:noescape
func Forward53Cas0Row(data, tmp []int32)
