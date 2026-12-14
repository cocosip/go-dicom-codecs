// Package t1 contains Tier-1 (EBCOT) context modeling and state tables.
package t1

// EBCOT Tier-1 Context Modeling
// Reference: ISO/IEC 15444-1:2019 Annex D
// Based on reference t1.c implementation

// Context labels for EBCOT encoding/decoding
// There are 19 context types (0-18) used in the three coding passes
const (
	// Zero Coding contexts (0-8)
	// Used in Significance Propagation and Cleanup passes
	CTXZCSTART = 0
	CTXZCEND   = 8

	// Sign Coding contexts (9-13)
	// Used when encoding/decoding sign bits
	CTXSCSTART = 9
	CTXSCEND   = 13

	// Magnitude Refinement contexts (14-16)
	// Used in Magnitude Refinement pass
	CTXMRSTART = 14
	CTXMREND   = 16

	// Run-Length context (17)
	// Used for run-length coding in Cleanup pass
	CTXRL = 17

	// Uniform context (18)
	// Used for sign magnitude bits
	CTXUNI = 18

	// Total number of contexts
	NUMCONTEXTS = 19
)

// Code-block style flags (ISO/IEC 15444-1 Table A.18)
const (
	CblkStyleLazy    = 0x01
	CblkStyleReset   = 0x02
	CblkStyleTermAll = 0x04
	CblkStylePterm   = 0x10
	CblkStyleSegsym  = 0x20
)

// Coefficient state flags
// Each coefficient in a code-block has associated state flags
const (
	// Significance flag - coefficient is significant (non-zero)
	T1Sig = 0x0001

	// Refinement flag - coefficient has been refined
	T1Refine = 0x0002

	// Visit flag - coefficient has been visited in current pass
	T1Visit = 0x0004

	// Neighbor significance flags (8 directions)
	T1SigN  = 0x0008 // North (above)
	T1SigS  = 0x0010 // South (below)
	T1SigW  = 0x0020 // West (left)
	T1SigE  = 0x0040 // East (right)
	T1SigNW = 0x0080 // Northwest
	T1SigNE = 0x0100 // Northeast
	T1SigSW = 0x0200 // Southwest
	T1SigSE = 0x0400 // Southeast

	// Mask for all neighbor significance flags
	T1SigNeighbors = T1SigN | T1SigS | T1SigW | T1SigE |
		T1SigNW | T1SigNE | T1SigSW | T1SigSE

	// Sign flag - coefficient sign (0 = positive, 1 = negative)
	T1Sign = 0x0800

	// Neighbor sign flags
	T1SignN = 0x1000
	T1SignS = 0x2000
	T1SignW = 0x4000
	T1SignE = 0x8000
)

