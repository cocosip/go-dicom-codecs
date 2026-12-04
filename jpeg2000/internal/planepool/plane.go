// Package planepool recycles the image-sized coefficient planes that a decode
// allocates per tile. A plane is cleared on reuse because a tile only writes
// the code blocks it actually decodes.
package planepool

import "sync"

var pool = sync.Pool{
	New: func() any { return []int32{} },
}

// Acquire returns a zeroed plane of n elements.
func Acquire(n int) []int32 {
	p, _ := pool.Get().([]int32)
	if cap(p) < n {
		return make([]int32, n)
	}
	p = p[:n]
	clear(p)
	return p
}

// Release hands a plane back once nothing reads it any more.
func Release(p []int32) {
	if cap(p) > 0 {
		pool.Put(p[:0])
	}
}
