//go:build windows

package main

import (
	"testing"
	"time"
)

// TestClockScalesTicks guards the tick-to-nanosecond arithmetic the codec
// samples depend on. It is deterministic: one second of counter ticks must
// convert to exactly one second.
func TestClockScalesTicks(t *testing.T) {
	if tick.frequency <= 0 {
		t.Fatal("benchmark clock fell back to the wall clock")
	}
	if got := tick.elapsed(0, tick.frequency); got != int64(time.Second) {
		t.Fatalf("one second of ticks converted to %d ns", got)
	}
	if got := tick.elapsed(0, tick.frequency/1000); got != int64(time.Millisecond) {
		t.Fatalf("one millisecond of ticks converted to %d ns", got)
	}
}
