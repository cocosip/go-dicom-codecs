// Package lossless provides JPEG 2000 Lossless codec implementations.
package lossless

import (
	"context"
	"fmt"

	"github.com/cocosip/go-dicom-codecs/jpeg2000"
	"github.com/cocosip/go-dicom-codecs/jpeg2000/internal/dicomcodec"
	"github.com/cocosip/go-dicom-codecs/jpeg2000/internal/dicomparams"
	"github.com/cocosip/go-dicom/pkg/dicom/codec"
	"github.com/cocosip/go-dicom/pkg/dicom/transfer"
)

var _ codec.Codec = (*Codec)(nil)

const j2kLosslessName = "JPEG 2000 Lossless"

// Codec implements the JPEG 2000 Lossless codec
// Transfer Syntax UID: 1.2.840.10008.1.2.4.90
type Codec struct {
	transferSyntax *transfer.Syntax
}

// NewCodec creates a new JPEG 2000 Lossless codec
func NewCodec() *Codec {
	return NewCodecWithTransferSyntax(transfer.JPEG2000Lossless)
}

// NewCodecWithTransferSyntax allows constructing the codec for alternate JPEG 2000 transfer syntaxes.
func NewCodecWithTransferSyntax(ts *transfer.Syntax) *Codec {
	return &Codec{
		transferSyntax: ts,
	}
}

// NewPart2MultiComponentLosslessCodec creates a JPEG 2000 Part 2 Multi-component Lossless codec (UID .92)
func NewPart2MultiComponentLosslessCodec() *Codec {
	return NewCodecWithTransferSyntax(transfer.JPEG2000Part2MultiComponentLosslessOnly)
}

// Name returns the codec name
func (c *Codec) Name() string {
	return j2kLosslessName
}

// TransferSyntax returns the transfer syntax this codec handles
func (c *Codec) TransferSyntax() *transfer.Syntax {
	return c.transferSyntax
}

// DefaultParameters returns the default codec parameters.
func (c *Codec) DefaultParameters() codec.Parameters {
	return NewLosslessParameters()
}

// Encode encodes pixel data to JPEG 2000 Lossless format
func (c *Codec) Encode(ctx context.Context, oldPixelData codec.FrameSource, newPixelData codec.FrameSink, parameters codec.Parameters) error {
	if err := dicomcodec.RequirePixelData(oldPixelData, newPixelData); err != nil {
		return err
	}
	frameInfo := oldPixelData.FrameInfo()
	losslessParams, err := c.extractLosslessParameters(parameters)
	if err != nil {
		return err
	}
	if err := losslessParams.Validate(); err != nil {
		return fmt.Errorf("invalid JPEG2000 lossless parameters: %w", err)
	}
	encParams := c.configureLosslessEncodeParams(frameInfo, losslessParams)
	if losslessParams.AllowMCT {
		dicomcodec.ApplyMCTParams(encParams, losslessParams)
	}
	encoder := jpeg2000.NewEncoder(encParams)
	return dicomcodec.EncodeFrames(ctx, oldPixelData, newPixelData, func(frameIndex int, frameData []byte) ([]byte, error) {
		encoded, err := encoder.Encode(frameData)
		if err != nil {
			return nil, fmt.Errorf("JPEG 2000 encode failed for frame %d: %w", frameIndex, err)
		}
		return encoded, nil
	})
}

func (c *Codec) extractLosslessParameters(parameters codec.Parameters) (*JPEG2000LosslessParameters, error) {
	if parameters == nil {
		return NewLosslessParameters(), nil
	}
	losslessParams, ok := parameters.(*JPEG2000LosslessParameters)
	if !ok || losslessParams == nil {
		return nil, fmt.Errorf("%w: JPEG 2000 Lossless requires *JPEG2000LosslessParameters, got %s", codec.ErrInvalidParameters, dicomparams.ParameterTypeName(parameters))
	}
	return losslessParams, nil
}

func (c *Codec) configureLosslessEncodeParams(frameInfo codec.FrameInfo, losslessParams *JPEG2000LosslessParameters) *jpeg2000.EncodeParams {
	encParams := jpeg2000.DefaultEncodeParams(
		int(frameInfo.Width),
		int(frameInfo.Height),
		int(frameInfo.SamplesPerPixel),
		int(frameInfo.BitDepth.BitsStored),
		frameInfo.PixelRepresentation.IsSigned(),
	)
	encParams.NumLevels = losslessParams.NumLevels
	encParams.ProgressionOrder = losslessParams.ProgressionOrder
	encParams.NumLayers = losslessParams.NumLayers
	targetRatio := losslessParams.TargetRatio
	if targetRatio <= 0 && losslessParams.Rate > 0 {
		targetRatio = rateToTargetRatio(losslessParams.Rate, int(frameInfo.BitDepth.BitsStored), int(frameInfo.BitDepth.BitsAllocated))
	}
	encParams.TargetRatio = targetRatio
	encParams.UsePCRDOpt = losslessParams.UsePCRDOpt || targetRatio > 0
	encParams.EnableMCT = losslessParams.AllowMCT
	encParams.AppendLosslessLayer = losslessParams.AppendLosslessLayer
	encParams.Comment = losslessParams.Comment
	if targetRatio > 0 && encParams.NumLayers <= 1 {
		encParams.NumLayers = dicomparams.LayersFromRateLevels(losslessParams.Rate, losslessParams.RateLevels)
	}
	if targetRatio > 0 && losslessParams.AppendLosslessLayer {
		encParams.NumLayers++
	}
	encParams.LayerRates = dicomparams.LayerRates(
		losslessParams.Rate,
		losslessParams.RateLevels,
		int(frameInfo.BitDepth.BitsStored),
		int(frameInfo.BitDepth.BitsAllocated),
		losslessParams.AppendLosslessLayer,
	)
	return encParams
}

// Decode decodes JPEG 2000 Lossless data to uncompressed pixel data
func (c *Codec) Decode(ctx context.Context, oldPixelData codec.FrameSource, newPixelData codec.FrameSink, _ codec.Parameters) error {
	if err := dicomcodec.RequirePixelData(oldPixelData, newPixelData); err != nil {
		return err
	}
	return dicomcodec.DecodeFrames(ctx, oldPixelData, newPixelData, dicomparams.Lossless, func(frameIndex int, frameData []byte, lend func(int) []byte) ([]byte, func(), error) {
		decoder := jpeg2000.NewDecoder()
		if err := decoder.Decode(frameData); err != nil {
			return nil, nil, fmt.Errorf("JPEG 2000 decode failed for frame %d: %w", frameIndex, err)
		}
		return decoder.GetPixelDataInto(lend), decoder.Release, nil
	})
}

// RegisterJPEG2000LosslessCodec registers the JPEG 2000 Lossless codec with the global registry
func RegisterJPEG2000LosslessCodec() {
	registry := codec.GlobalRegistry()
	j2kCodec := NewCodec()
	if _, err := registry.Replace(j2kCodec); err != nil {
		panic(err)
	}
}

// RegisterJPEG2000MCLosslessCodec registers JPEG 2000 Part 2 Multi-component lossless codec.
func RegisterJPEG2000MCLosslessCodec() {
	registry := codec.GlobalRegistry()
	j2kCodec := NewPart2MultiComponentLosslessCodec()
	if _, err := registry.Replace(j2kCodec); err != nil {
		panic(err)
	}
}

func init() {
	RegisterJPEG2000LosslessCodec()
	RegisterJPEG2000MCLosslessCodec()
}

func rateToTargetRatio(rate, bitsStored, bitsAllocated int) float64 {
	if rate <= 0 {
		return 0
	}
	if bitsAllocated <= 0 {
		bitsAllocated = bitsStored
	}
	if bitsStored <= 0 || bitsAllocated <= 0 {
		return float64(rate)
	}
	return float64(rate) * float64(bitsStored) / float64(bitsAllocated)
}
