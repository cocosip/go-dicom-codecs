package lossless14sv1

import (
	"github.com/cocosip/go-dicom-codecs/jpeg/lossless"
)

// Encode encodes pixel data to JPEG Lossless First-Order Prediction (SV1)
// format. SV1 is Process 14 with predictor 1 and point transform 0, so the
// lossless encoder produces the codestream.
// bitDepth: 2-16 bits per sample
func Encode(pixelData []byte, width, height, components, bitDepth int) ([]byte, error) {
	return lossless.Encode(pixelData, width, height, components, bitDepth, 1)
}

func losslessDifference(sample, predicted int) int {
	return sample - predicted
}
