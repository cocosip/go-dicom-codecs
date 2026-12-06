package t2

import "sync"

// tagTreePool recycles the precinct tag trees. A tile's packet encoder builds
// one inclusion and one zero-bitplane tree per precinct and drops them once the
// last packet of the tile is written; the pool lets the next precinct, tile or
// encode re-initialise those node arrays instead of allocating new ones.
var tagTreePool sync.Pool

// acquireTagTree returns a tree of the given leaf size with every node reset.
// A pooled tree keeps its backing array when it is large enough for the new
// shape, so only a shape larger than anything seen before allocates.
func acquireTagTree(width, height int) *TagTree {
	tt, _ := tagTreePool.Get().(*TagTree)
	if tt == nil {
		tt = &TagTree{}
	}
	tt.init(width, height)
	return tt
}

// releaseTagTree hands a tree back for reuse; acquireTagTree resets its state.
func releaseTagTree(tt *TagTree) {
	if tt != nil {
		tagTreePool.Put(tt)
	}
}
