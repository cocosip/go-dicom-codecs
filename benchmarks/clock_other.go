//go:build !windows

package main

import "time"

// clock is the tick source for the codec timers. On the supported non-Windows
// platforms the wall clock is already monotonic and nanosecond-based, which is
// fine for calls measured in milliseconds.
type clock struct{}

// newClock returns the platform's monotonic source.
func newClock() clock { return clock{} }

// tick reads the current clock value.
func (clock) tick() int64 { return time.Now().UnixNano() }

// elapsed converts the difference between two ticks to nanoseconds.
func (clock) elapsed(start, end int64) int64 { return end - start }
