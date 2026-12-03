// Package ht implements the HTJ2K (ISO/IEC 15444-15) codestream machinery used
// by this module's htj2k codecs.
//
// It covers the HT block coder (MEL, VLC, MagSgn, and the quad/sig-prop
// predictors) in subpackage block, plus the T2 packet machinery, wavelet
// transforms, and colour handling that turn code-blocks into a codestream.
//
// The package deals in codestream-level structures only. Frame-level plumbing,
// pixel layout, and DICOM transfer syntax handling stay with the htj2k codec
// packages that call into it.
package ht
