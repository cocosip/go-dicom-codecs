// Package codestream writes the codestream syntax shared by the classic
// JPEG 2000 and HTJ2K encoders.
//
// The two engines differ in a handful of marker fields and in how they turn
// coefficients into tile-part payloads, not in the SIZ/COD/QCD/RGN/COM/MCT
// segments or in the SOT framing. Plan carries the family divergences and
// Header/TilePlan carry the encoder state, so each segment and the tile-part
// assembly exist once.
package codestream
