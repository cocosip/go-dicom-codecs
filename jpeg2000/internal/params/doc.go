// Package j2kparams defines the encode-side parameter types shared by the
// classic JPEG 2000 and HTJ2K engines.
//
// Both engines used to declare their own EncodeParams with 37 of 38 fields
// identical, so a change to one silently diverged from the other. The types
// here are the single definition: codestream geometry, tile and precinct
// layout, rate-distortion and quantization settings, Part 2 MCT/MCC/MCO
// transform signalling, and Region of Interest configuration.
//
// The package is named j2kparams rather than params because the call sites
// overwhelmingly hold a local variable called params; sharing that name would
// force every caller into an import alias.
package j2kparams
