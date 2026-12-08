# JPEG Lossless (Process 14)

**Transfer Syntax UID**: 1.2.840.10008.1.2.4.57 (SOF3)

Lossless predictive coding with Huffman entropy coding, ITU-T T.81 Process 14.
[`jpeg/lossless14sv1`](../lossless14sv1) exposes the same engine for UID
.70 (Process 14, Selection 1: predictor 1 only).

## Predictors

| Predictor | Formula | Name |
| --- | --- | --- |
| 1 | Ra | Left |
| 2 | Rb | Above |
| 3 | Rc | Above-left |
| 4 | Ra + Rb - Rc | Linear |
| 5 | Ra + ((Rb - Rc) >> 1) | Adaptive left |
| 6 | Rb + ((Ra - Rc) >> 1) | Adaptive above |
| 7 | (Ra + Rb) / 2 | Average |

`Ra`, `Rb`, and `Rc` are the left, above, and above-left samples. Predictor 0
selects the predictor with the lowest measured prediction variance for the
frame.

## Features

- All seven predictors, plus frame-level auto-select
- 2-16 bits per sample, signed and unsigned (samples are coded as raw values,
  so two's-complement data is preserved)
- One or three components, no chroma subsampling
- Per-image optimal Huffman tables; three-component frames share one DC table,
  matching JPEG reference
- Grayscale frames carry a JFIF APP0 segment; RGB frames omit it so they cannot
  be misread as YCbCr
- Exact reconstruction: the encoder and decoder are lossless by construction

## Usage

### Direct functions

```go
import "github.com/cocosip/go-dicom-codecs/jpeg/lossless"

// predictor 0 selects automatically, 1-7 pin one predictor.
encoded, err := lossless.Encode(pixelData, width, height, components, bitDepth, predictor)

decoded, w, h, components, bitDepth, err := lossless.Decode(encoded)
```

### Codec interface

```go
c := lossless.NewLosslessCodec(2) // pass 0 to auto-select
params := lossless.NewLosslessParameters().WithPredictor(2)
err := c.Encode(ctx, srcPixelData, dstPixelData, params) // codec.FrameSource/FrameSink
```

The parameter is also reachable by name: `params.SetParameter("predictor", 2)`.

### Registry

```go
lossless.RegisterLosslessCodec(2) // replaces the registered .57 codec

c, ok := codec.GlobalRegistry().Lookup(transfer.JPEGLossless)
```

### Helpers

- `lossless.Predictor(predictor, ra, rb, rc)` applies one predictor
- `lossless.PredictorName(predictor)` returns its human-readable name
- `lossless.SelectBestPredictor(samples, width, height)` returns the
  lowest-variance predictor

## Measured compression

Corpus: [benchmarks/fixtures](../../benchmarks/fixtures). The benchmark matrix
pins predictor 2. Sizes are JPEG codestreams for one frame.

| Predictor | `mono16-unsigned` 256×256 16-bit | Ratio | `rgb8-odd` 257×255 RGB | Ratio |
| --- | --- | --- | --- | --- |
| 1 | 80576 | 1.63x | 103112 | 1.91x |
| 2 | 78416 | 1.67x | 104277 | 1.89x |
| 3 | 82102 | 1.60x | 117004 | 1.68x |
| 4 | 79187 | 1.66x | 93839 | 2.10x |
| 5 | 77909 | 1.68x | 96945 | 2.03x |
| 6 | 77220 | 1.70x | 97949 | 2.01x |
| 7 | 76840 | 1.71x | 100453 | 1.96x |

No predictor wins everywhere; choose one from the data or use auto-select.

## Interoperability

Checked with `go run ./benchmarks -codec jpeg -reference <adapter>` against
JPEG reference:

- `mono16-unsigned` (predictor 2) and `mono16-signed` (SV1) streams are
  byte-identical to the reference encoder, and both decoders reproduce the
  source exactly.
- The RGB Process 14 stream is 16 bytes smaller than the reference stream
  (104277 vs 104293). All four encoder/decoder pairings still reproduce the
  source with maximum sample error 0.
- Frozen JPEG reference streams (`ref-jpeg-lossless-p14`, `ref-jpeg70`) decode
  with maximum sample error 0.

See the [validation guide](../../docs/codec-performance-validation.md) for the
runner options.

## Limits

- One or three components only.
- Auto-select analyzes the whole frame before encoding, which costs an extra
  pass and a full-frame integer copy. Pin a predictor for latency-sensitive
  paths.
- This is not JPEG-LS; see [`jpegls`](../../jpegls) for LOCO-I compression.

## References

- ITU-T T.81: Lossless mode (Annex H)
- DICOM PS3.5 A.4.1: JPEG image compression
- [Validation guide](../../docs/codec-performance-validation.md)
