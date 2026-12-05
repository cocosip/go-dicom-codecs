// Package planepool recycles the coefficient planes a decode allocates per tile
// and, separately, per code block. A plane is cleared on reuse because a tile
// only writes the code blocks it actually decodes.
package planepool

import "sync"

var (
	tilePool  = sync.Pool{New: func() any { return []int32{} }}
	blockPool = sync.Pool{New: func() any { return []int32{} }}
	floatPool = sync.Pool{New: func() any { return []float32{} }}
)

// Acquire returns a zeroed tile-sized plane of n elements.
func Acquire(n int) []int32 { return acquire(&tilePool, n) }

// Release hands a tile-sized plane back once nothing reads it any more.
func Release(p []int32) { keep(&tilePool, p) }

// AcquireBlock returns a zeroed code-block-sized plane of n elements.
func AcquireBlock(n int) []int32 { return acquire(&blockPool, n) }

// AcquireBlockDirty returns a code-block-sized plane of n elements without
// clearing it, for a caller that overwrites every element before reading one.
func AcquireBlockDirty(n int) []int32 {
	p, _ := blockPool.Get().([]int32)
	if cap(p) < n {
		return make([]int32, n)
	}
	return p[:n]
}

// AcquireDirty returns a tile-sized plane of n elements without clearing it,
// for a caller that overwrites every element before reading one.
func AcquireDirty(n int) []int32 {
	p, _ := tilePool.Get().([]int32)
	if cap(p) < n {
		return make([]int32, n)
	}
	return p[:n]
}

// AcquireFloatDirty returns a float32 scratch plane of n elements without
// clearing it, for a caller that overwrites every element before reading one.
func AcquireFloatDirty(n int) []float32 {
	p, _ := floatPool.Get().([]float32)
	if cap(p) < n {
		return make([]float32, n)
	}
	return p[:n]
}

// ReleaseFloat hands a float32 scratch plane back once nothing reads it.
func ReleaseFloat(p []float32) {
	if cap(p) > 0 {
		//nolint:staticcheck // The pool hands slices straight to the caller, so
		// boxing one slice header per release beats threading a pointer through
		// every release site.
		floatPool.Put(p[:0])
	}
}

// ReleaseBlock hands a code-block plane back once its coefficients have been
// copied into a tile.
func ReleaseBlock(p []int32) { keep(&blockPool, p) }

func acquire(pool *sync.Pool, n int) []int32 {
	p, _ := pool.Get().([]int32)
	if cap(p) < n {
		return make([]int32, n)
	}
	p = p[:n]
	clear(p)
	return p
}

func keep(pool *sync.Pool, p []int32) {
	if cap(p) > 0 {
		//nolint:staticcheck // The pool hands slices straight to the caller, so
		// boxing one slice header per release beats threading a pointer through
		// every release site.
		pool.Put(p[:0])
	}
}
