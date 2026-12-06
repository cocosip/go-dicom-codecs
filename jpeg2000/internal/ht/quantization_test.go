package ht

import (
	"bytes"
	"reflect"
	"testing"

	j2kparams "github.com/cocosip/go-dicom-codecs/jpeg2000/internal/params"

	"github.com/cocosip/go-dicom-codecs/jpeg2000/internal/ht/block"
)

func TestApplyIrreversibleWaveletTransformQuantizesWithoutDecomposition(t *testing.T) {
	encoder := &Encoder{params: &j2kparams.EncodeParams{
		BitDepth:  16,
		NumLevels: 0,
		Lossless:  false,
	}}
	input := [][]float32{{-0.5, 0.5}}
	want := [][]int32{{-1073741824, 1073741824}}

	got := encoder.applyIrreversibleWaveletTransform(input, 2, 1, 0, 0)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("irreversible coefficients = %v, want %v", got, want)
	}
}

func TestLossyEncoderConfiguresIrreversibleCleanupTransfer(t *testing.T) {
	reversibleData := make([]int32, 16)
	irreversibleData := make([]int32, 16)
	for i := range reversibleData {
		reversibleData[i] = 1
		irreversibleData[i] = 1 << 9
	}

	reference := block.NewEncoder(4, 4)
	reference.SetKMax(22)
	want, err := reference.Encode(reversibleData, 1, 0)
	if err != nil {
		t.Fatalf("encode reversible reference: %v", err)
	}

	encoder := &Encoder{params: &j2kparams.EncodeParams{Lossless: false}}
	got, err := encoder.newCodeBlockEncoder(4, 4, 22).Encode(irreversibleData, 1, 0)
	if err != nil {
		t.Fatalf("encode lossy cleanup block: %v", err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("lossy cleanup = % X, want irreversible transfer bytes % X", got, want)
	}
}
