//go:build windows

package main

import (
	"syscall"
	"time"
	"unsafe"
)

var (
	clockAPI             = syscall.NewLazyDLL("kernel32.dll")
	performanceCounter   = clockAPI.NewProc("QueryPerformanceCounter")
	performanceFrequency = clockAPI.NewProc("QueryPerformanceFrequency")
)

// clock is the tick source for the codec timers.
//
// The Go wall clock is far too coarse for these calls on Windows: it advances
// only a handful of times per million reads, so a millisecond-long codec call
// measures as zero in most samples. QueryPerformanceCounter is the clock the
// C/C++ reference adapter's steady_clock reads, so both sides are measured
// alike. Without a usable counter the clock falls back to the wall clock and
// still reports nanoseconds.
type clock struct {
	frequency int64
}

// newClock returns the highest-resolution monotonic source the platform offers.
func newClock() clock {
	var frequency int64
	// A failing call leaves frequency at zero, which selects the wall clock.
	_, _, _ = performanceFrequency.Call(uintptr(unsafe.Pointer(&frequency)))
	if frequency <= 0 {
		frequency = 0
	}
	return clock{frequency: frequency}
}

// tick reads the current counter value.
func (c clock) tick() int64 {
	if c.frequency == 0 {
		return time.Now().UnixNano()
	}
	var value int64
	_, _, _ = performanceCounter.Call(uintptr(unsafe.Pointer(&value)))
	return value
}

// elapsed converts the counter difference between two ticks to nanoseconds.
func (c clock) elapsed(start, end int64) int64 {
	if c.frequency == 0 {
		return end - start
	}
	return (end - start) * int64(time.Second) / c.frequency
}
