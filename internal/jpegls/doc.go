// Package jpegls holds the single JPEG-LS (ISO/IEC 14495-1) implementation used
// by this module's lossless and near-lossless codecs.
//
// JPEG-LS near-lossless is the same coding process as lossless with a non-zero
// NEAR parameter, so both public packages in jpegls/ are thin adapters over this
// one implementation: Encode/EncodeWithNear and Decode differ only in whether
// NEAR is fixed at zero or read from and written to the stream.
//
// The package contains no DICOM or frame-container handling. It consumes and
// produces a bare JPEG-LS codestream, and takes the container pieces it needs
// from internal/jpegseg.
package jpegls
