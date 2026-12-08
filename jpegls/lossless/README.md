# JPEG-LS Lossless

**Transfer Syntax UID**: 1.2.840.10008.1.2.4.80

Lossless JPEG-LS coding per ISO/IEC 14495-1 (ITU-T T.87), the LOCO-I algorithm:
median edge detector prediction, context modelling with bias correction,
Golomb-Rice entropy coding, and run mode for flat regions.

## Features

- 2-16 bits per sample, one or three components, signed and unsigned samples
  (samples are coded as raw words, so two's-complement data is preserved)
- Encodes ILV 0 (monochrome) and ILV 2 (sample-interleaved color) scans
- Decodes ILV 0, ILV 1 (line-interleaved) and ILV 2 scans
- Writes the LSE preset coding parameters segment for samples wider than 12
  bits, matching the JPEG-LS reference encoder and the DICOM PS3.5 A.4.3
  requirement that the interchange format carry all parameter specifications
- Exact reconstruction: the encoder and decoder are lossless by construction

## Usage

### Direct functions

```go
import "github.com/cocosip/go-dicom-codecs/jpegls/lossless"

encoded, err := lossless.Encode(pixelData, width, height, components, bitDepth)

decoded, w, h, components, bitDepth, err := lossless.Decode(encoded)
```

### Codec interface

```go
c := lossless.NewJPEGLSLosslessCodec()
err := c.Encode(ctx, srcPixelData, dstPixelData, nil) // codec.FrameSource/FrameSink
err = c.Decode(ctx, srcPixelData, dstPixelData, nil)
```

### Registry

```go
lossless.RegisterJPEGLSLosslessCodec() // replaces the registered .80 codec

c, ok := codec.GlobalRegistry().Lookup(transfer.JPEGLSLossless)
```

## Measured results

Corpus: [benchmarks/fixtures](../../benchmarks/fixtures) through
`go run ./benchmarks -codec jpegls-lossless`. Ratios are raw frame bytes
divided by codestream bytes.

| Fixture | Raw bytes | Encoded | Ratio |
| --- | --- | --- | --- |
| `mono12-detail` 256×256, 12-bit | 131072 | 50148 | 2.61x |
| `mono16-signed` 256×256, 16-bit | 131072 | 35923 | 3.65x |
| `rgb8-odd` 257×255, RGB 8-bit | 196605 | 76981 | 2.55x |

Throughput on a 512×512 8-bit monochrome frame: encode 8.5 ms (31 MB/s),
decode 9.2 ms (29 MB/s).

## Interoperability

Checked with `go run ./benchmarks -codec jpegls -reference <adapter>` against
the JPEG-LS reference implementation used by fo-dicom.Codecs:

- Every encoded stream is byte-identical to the reference encoder
  (`encoded_bytes_equal=true`), including 12-bit, 16-bit signed, and
  sample-interleaved RGB.
- Both decoders reproduce the source from either encoder's stream with maximum
  sample error 0.
- Frozen line-interleaved RGB streams from the fo-dicom acceptance corpus
  (`ref-jls80`) decode identically to the reference decoder.

The reference adapter encodes color as sample interleaved (ILV 2), which is
also what fo-dicom writes for interleaved pixel data. See the
[validation guide](../../docs/codec-performance-validation.md).

## Limits

- One scan per image. Separate component scans (ILV 0 with three components)
  are not supported.
- Restart markers are skipped without resetting the coding state, so streams
  that use restart intervals are not decoded correctly.
- Mapping table (LSE type 2/3) segments are not applied.
- Roughly 2.4-3.5 times slower than the C++ the JPEG-LS reference implementation; see the
  validation guide for per-case ratios.

## References

- ITU-T T.87 / ISO/IEC 14495-1: Lossless and near-lossless coding of
  continuous-tone still images
- DICOM PS3.5 A.4.3: JPEG-LS image compression
- [Validation guide](../../docs/codec-performance-validation.md)
