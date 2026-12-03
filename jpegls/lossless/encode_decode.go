package lossless

import (
	"github.com/cocosip/go-dicom-codecs/internal/jpegls"
)

// Decode decodes JPEG-LS lossless compressed data.
// Returns: pixelData, width, height, components, bitDepth, error.
//
// The NEAR parameter is read from the scan header. A stream carrying NEAR>0 is
// near-lossless; this function still decodes it, since JPEG-LS uses one
// decoding process for both. Use the nearlossless package when the NEAR value
// itself is needed.
func Decode(jpegLSData []byte) ([]byte, int, int, int, int, error) {
	pixelData, width, height, components, bitDepth, _, err := jpegls.Decode(jpegLSData)
	return pixelData, width, height, components, bitDepth, err
}

// DecodeInto decodes into storage supplied by lend; see jpegls.DecodeInto.
func DecodeInto(jpegLSData []byte, lend func(int) []byte) ([]byte, int, int, int, int, error) {
	pixelData, width, height, components, bitDepth, _, err := jpegls.DecodeInto(jpegLSData, lend)
	return pixelData, width, height, components, bitDepth, err
}

// Encode encodes pixel data to JPEG-LS lossless format (NEAR=0).
func Encode(pixelData []byte, width, height, components, bitDepth int) ([]byte, error) {
	return jpegls.Encode(pixelData, width, height, components, bitDepth)
}
