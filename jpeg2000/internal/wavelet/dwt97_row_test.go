package wavelet

import (
	"math"
	"math/rand/v2"
	"strconv"
	"testing"

	"github.com/cocosip/go-dicom-codecs/jpeg2000/internal/j2ksimd"
)

// The within-row kernels must reproduce the scalar line transform bit for bit:
// the byte-frozen encode tests and the decode digests depend on the exact
// float32 rounding sequence, so a one-ulp difference is a failure.

func dwt97TestWidths() []int {
	widths := []int{2, 3, 4, 5, 6, 7, 8, 9, 15, 16, 17, 31, 32, 33, 63, 64, 65}
	for w := 2; w <= 130; w++ {
		widths = append(widths, w)
	}
	widths = append(widths, 127, 128, 129, 130, 131, 191, 192, 193, 255, 256, 257, 511, 512, 513, 1000, 1024)
	return widths
}

type dwt97Fill struct {
	name string
	gen  func(i, width int) float32
}

func dwt97Fills() []dwt97Fill {
	rng := rand.New(rand.NewPCG(97, 0x5eed))
	random := make([]float32, 1024)
	for i := range random {
		random[i] = math.Float32frombits(rng.Uint32())
	}
	return []dwt97Fill{
		{"zeros", func(_, _ int) float32 { return 0 }},
		{"negzero", func(_, _ int) float32 { return float32(math.Copysign(0, -1)) }},
		{"ramp", func(i, w int) float32 { return float32(i) - float32(w)/2 }},
		{"spanner", func(i, w int) float32 {
			v := math.MaxFloat32 / float32(w+2)
			if i%7 < 3 {
				return -v
			}
			return v
		}},
		{"subnormal", func(i, _ int) float32 {
			return math.Float32frombits(uint32(i%16) + 1)
		}},
		{"maxfloat", func(_, _ int) float32 { return math.MaxFloat32 }},
		{"minfloat", func(_, _ int) float32 { return -math.MaxFloat32 }},
		{"tiny", func(_, _ int) float32 { return math.SmallestNonzeroFloat32 }},
		{"randombits", func(i, _ int) float32 { return random[i%len(random)] }},
	}
}

func dwt97Profiles() []struct {
	name string
	p    Profile
} {
	return []struct {
		name string
		p    Profile
	}{
		{"OpenJPEG", OpenJPEG97},
		{"OpenJPH", OpenJPH97},
	}
}

func sameBits(t *testing.T, label string, got, want []float32) {
	t.Helper()
	for i := range want {
		g, w := math.Float32bits(got[i]), math.Float32bits(want[i])
		if g == w {
			continue
		}
		// Two NaNs with different payloads are the same result: which NaN a
		// single-precision add propagates depends on the operand order the
		// compiler picks, and no codec sample is ever a NaN. Every other
		// difference, including an infinity or a subnormal, is a failure.
		if got[i] != got[i] && want[i] != want[i] {
			continue
		}
		t.Fatalf("%s: sample %d = %08x (%v), want %08x (%v)", label, i, g, got[i], w, want[i])
	}
}

func TestForward97Cas0RowMatchesScalar(t *testing.T) {
	fills := dwt97Fills()
	profiles := dwt97Profiles()
	widths := dwt97TestWidths()
	for _, width := range widths {
		for _, fill := range fills {
			src := make([]float32, width)
			for i := range src {
				src[i] = fill.gen(i, width)
			}
			for _, pr := range profiles {
				want := append([]float32(nil), src...)
				scratch := make([]float32, width)
				forward97_1DFloat32(want, scratch, true, pr.p)

				got := append([]float32(nil), src...)
				tmp := make([]float32, width)
				j2ksimd.Forward97Cas0Row(got, tmp)

				sameBits(t, "fwd w="+strconv.Itoa(width)+" fill="+fill.name+" "+pr.name, got, want)
			}
		}
	}
}

func TestInverse97Cas0RowMatchesScalar(t *testing.T) {
	fills := dwt97Fills()
	profiles := dwt97Profiles()
	widths := dwt97TestWidths()
	for _, width := range widths {
		for _, fill := range fills {
			src := make([]float32, width)
			for i := range src {
				src[i] = fill.gen(i, width)
			}
			for _, pr := range profiles {
				want := append([]float32(nil), src...)
				scratch := make([]float32, width)
				inverse97_1D(want, scratch, true, pr.p)

				got := append([]float32(nil), src...)
				tmp := make([]float32, width)
				j2ksimd.Inverse97Cas0Row(got, tmp, float32(K97), pr.p.HighScale)

				sameBits(t, "inv w="+strconv.Itoa(width)+" fill="+fill.name+" "+pr.name, got, want)
			}
		}
	}
}

// TestForward97Cas0x8MatchesScalar pins the eight-lane column kernel at the
// block level: every lane is one column, and each column of an oct block must
// reproduce the scalar line transform's [L | H] bit for bit, on both profiles.
func TestForward97Cas0x8MatchesScalar(t *testing.T) {
	fills := dwt97Fills()
	profiles := dwt97Profiles()
	heights := dwt97TestWidths()
	for _, height := range heights {
		for _, fill := range fills {
			block := make([]float32, 8*height)
			for i := range block {
				block[i] = fill.gen(i, 8*height)
			}
			want := make([]float32, 8*height)
			scratch := make([]float32, height)
			line := make([]float32, height)
			for _, pr := range profiles {
				for l := 0; l < 8; l++ {
					for y := 0; y < height; y++ {
						line[y] = block[y*8+l]
					}
					forward97_1DFloat32(line, scratch, true, pr.p)
					for y := 0; y < height; y++ {
						want[y*8+l] = line[y]
					}
				}
				got := append([]float32(nil), block...)
				out := make([]float32, 8*height)
				j2ksimd.Forward97Cas0x8(got, 0, height, out)

				sameBits(t, "fwd8 h="+strconv.Itoa(height)+" fill="+fill.name+" "+pr.name, out, want)
			}
		}
	}
}

// TestInverse97Cas0x8MatchesScalar is the inverse counterpart: the eight-lane
// kernel's interleaved reconstruction must match the scalar line transform's
// bit for bit, on both engines' high-pass scale.
func TestInverse97Cas0x8MatchesScalar(t *testing.T) {
	fills := dwt97Fills()
	profiles := dwt97Profiles()
	heights := dwt97TestWidths()
	for _, height := range heights {
		for _, fill := range fills {
			block := make([]float32, 8*height)
			for i := range block {
				block[i] = fill.gen(i, 8*height)
			}
			want := make([]float32, 8*height)
			scratch := make([]float32, height)
			line := make([]float32, height)
			for _, pr := range profiles {
				for l := 0; l < 8; l++ {
					for y := 0; y < height; y++ {
						line[y] = block[y*8+l]
					}
					inverse97_1D(line, scratch, true, pr.p)
					for y := 0; y < height; y++ {
						want[y*8+l] = line[y]
					}
				}
				got := append([]float32(nil), block...)
				out := make([]float32, 8*height)
				j2ksimd.Inverse97Cas0x8(got, 0, height, out, float32(K97), pr.p.HighScale)

				sameBits(t, "inv8 h="+strconv.Itoa(height)+" fill="+fill.name+" "+pr.name, out, want)
			}
		}
	}
}

// TestForward97Cas0x8DstMatchesBlock pins the fused eight-lane forward kernel.
// It lifts one to three octs in place and writes the scaled coefficients
// straight into destination rows instead of a dense result block, so its rows
// must reproduce the block kernel's [L | H] output lane for lane, starting from
// an oct offset inside the block, with both a dense row stride and row strides
// that pad trailing columns. The guard check also fails on a single element
// written outside the rows and columns the caller handed over.
func TestForward97Cas0x8DstMatchesBlock(t *testing.T) {
	const octsMax = 3
	const guard = 0x7f7f7f7f // finite, and never a kernel result
	heights := []int{2, 3, 4, 5, 6, 7, 8, 9, 15, 16, 17, 31, 32, 33, 63, 64, 65, 127, 128, 129, 255, 256, 257}
	fills := dwt97Fills()
	for _, height := range heights {
		for _, fill := range fills {
			block := make([]float32, octsMax*8*height)
			for i := range block {
				block[i] = fill.gen(i, octsMax*8*height)
			}
			want := make([]float32, octsMax*8*height)
			for o := 0; o < octsMax; o++ {
				in := append([]float32(nil), block[o*8*height:(o+1)*8*height]...)
				j2ksimd.Forward97Cas0x8(in, 0, height, want[o*8*height:])
			}
			for _, octs := range []int{1, 2, 3} {
				for _, baseOct := range []int{0, octsMax - octs} {
					for _, pad := range []int{0, 1, 8} {
						stride := 8*octs + pad
						dst := make([]float32, (height+2)*stride)
						for i := range dst {
							dst[i] = math.Float32frombits(guard)
						}
						work := append([]float32(nil), block...)
						j2ksimd.Forward97Cas0x8Dst(work, baseOct*8*height, octs, height, dst, stride)

						ctx := "fwd8dst h=" + strconv.Itoa(height) + " fill=" + fill.name +
							" octs=" + strconv.Itoa(octs) + " base=" + strconv.Itoa(baseOct) +
							" stride=" + strconv.Itoa(stride)
						for i := 0; i < height; i++ {
							for o := 0; o < octs; o++ {
								for l := 0; l < 8; l++ {
									got := dst[i*stride+8*o+l]
									w := want[(baseOct+o)*8*height+i*8+l]
									if math.Float32bits(got) == math.Float32bits(w) ||
										(got != got && w != w) {
										continue
									}
									t.Fatalf("%s: row %d oct %d lane %d = %08x, want %08x",
										ctx, i, o, l, math.Float32bits(got), math.Float32bits(w))
								}
							}
						}
						for i := 0; i < height+2; i++ {
							first := 0
							if i < height {
								first = 8 * octs
							}
							for at := i*stride + first; at < (i+1)*stride; at++ {
								if math.Float32bits(dst[at]) != guard {
									t.Fatalf("%s: wrote outside the window: row %d, offset %d", ctx, i, at-i*stride)
								}
							}
						}
					}
				}
			}
		}
	}
}
