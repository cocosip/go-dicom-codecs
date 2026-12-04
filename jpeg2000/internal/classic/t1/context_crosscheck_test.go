package t1

import "testing"

// The encoder still keeps one flag field per row while the decoder packs three
// bits per row into a column word, so the decoder's generated context tables are
// checked against the encoder's context functions here: both must answer the same
// context for the same neighbourhood, on every orientation.

func TestDecodeZeroContextsMatchEncoder(t *testing.T) {
	cells := [8]struct{ sig, pattern uint32 }{
		{T1SigN, 1}, {T1SigS, 7}, {T1SigW, 3}, {T1SigE, 5},
		{T1SigNW, 0}, {T1SigNE, 2}, {T1SigSW, 6}, {T1SigSE, 8},
	}
	for neighbors := 0; neighbors < 256; neighbors++ {
		var encoderFlags, pattern uint32
		for i, cell := range cells {
			if neighbors&(1<<i) != 0 {
				encoderFlags |= cell.sig
				pattern |= 1 << cell.pattern
			}
		}
		for orient := 0; orient < 4; orient++ {
			want := getZeroCodingContext(encoderFlags, orient)
			if got := stripeZeroContexts[orient][pattern]; got != want {
				t.Fatalf("neighbors=%08b orient=%d: decoder=%d encoder=%d", neighbors, orient, got, want)
			}
		}
	}
}

func TestDecodeSignContextsMatchEncoder(t *testing.T) {
	cardinals := [4]struct{ sig, sign uint32 }{
		{T1SigN, T1SignN}, {T1SigS, T1SignS}, {T1SigW, T1SignW}, {T1SigE, T1SignE},
	}
	for mask := 0; mask < 256; mask++ {
		var encoderFlags, significance, signs uint32
		for i, cardinal := range cardinals {
			if mask&(1<<i) != 0 {
				significance |= 1 << uint(i)
				encoderFlags |= cardinal.sig
			}
			if mask&(1<<(i+4)) != 0 {
				signs |= 1 << uint(i)
				encoderFlags |= cardinal.sign
			}
		}
		wantCtx, wantPred := getSignContexts(encoderFlags)
		entry := stripeSignContexts[significance|signs<<4]
		if entry.ctx != wantCtx || entry.pred != (wantPred != 0) {
			t.Fatalf("mask=%08b: decoder=(%d,%v) encoder=(%d,%d)", mask, entry.ctx, entry.pred, wantCtx, wantPred)
		}
	}
}
