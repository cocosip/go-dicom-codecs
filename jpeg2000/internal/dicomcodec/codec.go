// Package dicomcodec holds the frame plumbing shared by the JPEG 2000 lossless,
// JPEG 2000 lossy and HTJ2K DICOM codec adapters: the frame-source loops, the
// frame transfer into and out of the engines, and the YBR to RGB preparation
// used before encoding.
package dicomcodec

import (
	"context"
	"fmt"

	"github.com/cocosip/go-dicom-codecs/jpeg2000/internal/dicomparams"
	"github.com/cocosip/go-dicom/pkg/dicom/codec"
)

// RequirePixelData rejects nil source and destination pixel data holders.
func RequirePixelData(oldPixelData codec.FrameSource, newPixelData codec.FrameSink) error {
	if oldPixelData == nil || newPixelData == nil {
		return fmt.Errorf("source and destination PixelData cannot be nil")
	}
	return nil
}

// EncodeFrames drives the shared encode frame loop. encode returns the encoded
// bytes for one frame and is responsible for its own error wrapping.
func EncodeFrames(
	ctx context.Context,
	oldPixelData codec.FrameSource,
	newPixelData codec.FrameSink,
	encode func(frameIndex int, frameData []byte) ([]byte, error),
) error {
	frameCount := oldPixelData.FrameCount()
	if frameCount == 0 {
		return fmt.Errorf("source pixel data is empty (no frames)")
	}
	for frameIndex := 0; frameIndex < frameCount; frameIndex++ {
		frameData, err := oldPixelData.Frame(ctx, frameIndex)
		if err != nil {
			return fmt.Errorf("failed to get frame %d: %w", frameIndex, err)
		}
		if len(frameData) == 0 {
			return fmt.Errorf("frame %d pixel data is empty", frameIndex)
		}
		encoded, err := encode(frameIndex, frameData)
		if err != nil {
			return err
		}
		if err := newPixelData.AddFrame(ctx, encoded); err != nil {
			return fmt.Errorf("failed to add encoded frame %d: %w", frameIndex, err)
		}
	}
	return nil
}

// DecodeFrames drives the shared decode frame loop. decode returns the decoded
// pixels and the release function for the decoder that produced them; the
// classic engines release before the pixels are added to the destination and
// the HT engine releases afterwards. lend is the destination's frame-buffer
// lender when it has one, so the decoder can pack straight into the sink.
func DecodeFrames(
	ctx context.Context,
	oldPixelData codec.FrameSource,
	newPixelData codec.FrameSink,
	mode dicomparams.Mode,
	decode func(frameIndex int, frameData []byte, lend func(int) []byte) (pixels []byte, release func(), err error),
) error {
	frameCount := oldPixelData.FrameCount()
	if frameCount == 0 {
		return fmt.Errorf("source pixel data is empty (no frames)")
	}
	var lend func(int) []byte
	if lender, ok := newPixelData.(interface{ LendFrameBuffer(int) []byte }); ok {
		lend = lender.LendFrameBuffer
	}
	for frameIndex := 0; frameIndex < frameCount; frameIndex++ {
		frameData, err := oldPixelData.Frame(ctx, frameIndex)
		if err != nil {
			return fmt.Errorf("failed to get frame %d: %w", frameIndex, err)
		}
		if len(frameData) == 0 {
			return fmt.Errorf("frame %d pixel data is empty", frameIndex)
		}
		pixels, release, err := decode(frameIndex, frameData, lend)
		if err != nil {
			return err
		}
		if mode != dicomparams.HTJ2K {
			release()
		}
		if err := newPixelData.AddFrame(ctx, pixels); err != nil {
			return fmt.Errorf("failed to add decoded frame %d: %w", frameIndex, err)
		}
		if mode == dicomparams.HTJ2K {
			release()
		}
	}
	return nil
}
