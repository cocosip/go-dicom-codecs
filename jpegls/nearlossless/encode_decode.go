// Package nearlossless implements JPEG-LS near-lossless coding (DICOM transfer
// syntax 1.2.840.10008.1.2.4.81).
//
// The coding process is identical to lossless JPEG-LS except for the NEAR
// parameter, which bounds the maximum per-sample error. Both share one
// implementation in internal/jpegls; this package is the near-lossless adapter.
package nearlossless

import (
	"github.com/cocosip/go-dicom-codecs/internal/jpegls"
)

// Encode encodes pixel data to JPEG-LS near-lossless format.
// near is the maximum permitted per-sample error; near=0 means lossless.
func Encode(pixelData []byte, width, height, components, bitDepth, near int) ([]byte, error) {
	return jpegls.EncodeWithNear(pixelData, width, height, components, bitDepth, near)
}

// Decode decodes JPEG-LS compressed data.
// Returns: pixelData, width, height, components, bitDepth, near, error.
func Decode(jpegLSData []byte) ([]byte, int, int, int, int, int, error) {
	return jpegls.Decode(jpegLSData)
}

// DecodeInto decodes into storage supplied by lend; see jpegls.DecodeInto.
func DecodeInto(jpegLSData []byte, lend func(int) []byte) ([]byte, int, int, int, int, int, error) {
	return jpegls.DecodeInto(jpegLSData, lend)
}

// Decoder is the JPEG-LS decoder used by the near-lossless codec.
type Decoder = jpegls.Decoder

// NewDecoder creates a decoder.
func NewDecoder() *Decoder { return jpegls.NewDecoder() }
