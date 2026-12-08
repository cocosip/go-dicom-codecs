# JPEG-LS Near-Lossless

**Transfer Syntax UID**: 1.2.840.10008.1.2.4.81

Near-lossless JPEG-LS coding per ISO/IEC 14495-1 (ITU-T T.87). The stream
carries the NEAR parameter and guarantees that every reconstructed sample is
within ±NEAR of the source sample. NEAR=0 is lossless.

## Features

- 2-16 bits per sample, one or three components, signed and unsigned samples
- NEAR from 0 to 255; the default is 3, matching fo-dicom.Codecs
- Encodes ILV 0 (monochrome) and ILV 2 (sample-interleaved color) scans
- Decodes ILV 0, ILV 1 (line-interleaved) and ILV 2 scans
- Writes the LSE preset coding parameters segment for samples wider than 12
  bits, including the NEAR-adjusted thresholds
- Error bound: |reconstructed - original| ≤ NEAR for every sample

## Usage

### Direct functions

```go
import "github.com/cocosip/go-dicom-codecs/jpegls/nearlossless"

encoded, err := nearlossless.Encode(pixelData, width, height, components, bitDepth, near)

// Decode also returns the NEAR value found in the codestream.
decoded, w, h, components, bitDepth, actualNear, err := nearlossless.Decode(encoded)
```

### Codec interface

```go
c := nearlossless.NewJPEGLSNearLosslessCodec(3) // default NEAR
params := nearlossless.NewNearLosslessParameters().WithNEAR(3)
err := c.Encode(ctx, srcPixelData, dstPixelData, params) // codec.FrameSource/FrameSink
err = c.Decode(ctx, srcPixelData, dstPixelData, nil)
```

`SetParameter("near", 3)` and `GetParameter("near")` expose the same value
through the generic parameter interface. An out-of-range NEAR is clamped to 3
by `Validate`.

### Registry

```go
nearlossless.RegisterJPEGLSNearLosslessCodec(3) // replaces the registered .81 codec

c, ok := codec.GlobalRegistry().Lookup(transfer.JPEGLSNearLossless)
```

## Measured results

Corpus: [benchmarks/fixtures](../../benchmarks/fixtures) with NEAR=3 through
`go run ./benchmarks -codec jpegls-near`. Ratios are raw frame bytes divided by
codestream bytes.

| Fixture | Raw bytes | Encoded | Ratio |
| --- | --- | --- | --- |
| `mono12-detail` 256×256, 12-bit | 131072 | 27459 | 4.77x |
| `mono10-inverted` 256×256, 10-bit | 131072 | 13645 | 9.60x |
| `rgb8-odd` 257×255, RGB 8-bit | 196605 | 35572 | 5.53x |

Maximum reconstruction error is 3 for each row, as the NEAR bound requires.
Throughput on a 512×512 8-bit monochrome frame: encode 13.7 ms (19 MB/s),
decode 9.3 ms (28 MB/s). Encoding is slower than lossless because of the
NEAR-dependent quantization of prediction errors.

## Interoperability

Checked with `go run ./benchmarks -codec jpegls-near -reference <adapter>`
against the JPEG-LS reference implementation used by fo-dicom.Codecs:

- Every encoded stream is byte-identical to the reference encoder
  (`encoded_bytes_equal=true`), including sample-interleaved RGB and 12-bit
  monochrome.
- Both decoders reproduce the same samples from either encoder's stream, and
  the reconstruction stays within the NEAR bound.
- The frozen line-interleaved near-lossless stream from the fo-dicom
  acceptance corpus (`ref-jls81`) decodes identically to the reference
  decoder.

## Limits

- One scan per image. Separate component scans (ILV 0 with three components)
  are not supported.
- Restart markers are skipped without resetting the coding state, so streams
  that use restart intervals are not decoded correctly.
- Mapping table (LSE type 2/3) segments are not applied.
- NEAR above 0 is lossy by definition. For archival data use
  [JPEG-LS Lossless](../lossless) (UID .80) or NEAR=0.
- Roughly 2.1-3.5 times slower than the C++ the JPEG-LS reference implementation; see the
  validation guide for per-case ratios.

## References

- ITU-T T.87 / ISO/IEC 14495-1: Near-lossless mode and the NEAR parameter
- DICOM PS3.5 A.4.3: JPEG-LS image compression
- [Validation guide](../../docs/codec-performance-validation.md)
