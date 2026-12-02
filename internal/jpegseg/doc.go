// Package jpegseg holds the JPEG container layer shared by every JPEG-family
// codec in this module: marker constants, marker classification, segment
// reading/writing, and the format-level errors.
//
// It deliberately contains no codec algorithm. JPEG (DCT/Huffman) and JPEG-LS
// (LOCO-I/Golomb-Rice) share only this byte container, so this package is the
// single place for it rather than one codec family owning the other's needs.
package jpegseg
