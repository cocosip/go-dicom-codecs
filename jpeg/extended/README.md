# JPEG Extended (Process 2 & 4)

**Transfer Syntax UID**: 1.2.840.10008.1.2.4.51

Lossy sequential DCT for 8-bit and 12-bit samples (ITU-T T.81 Process 2 and 4).

## Implementation

- **8-bit** input is encoded with the [`jpeg/baseline`](../baseline) encoder and
  therefore starts with SOF0, the same marker that the fo-dicom Native codec
  writes for this transfer syntax. Eight-bit decoding uses Go's `image/jpeg`
  decoder.
- **12-bit** input uses the native sequential DCT implementation in this
  package: SOF1 with precision 12, its own forward and inverse DCT, per-image
  optimal Huffman tables, and a JFIF APP0 header. The 12-bit path is
  monochrome only (`components == 1`).

In the benchmark corpus, the 12-bit encoder output is byte-identical to
JPEG reference through the C/C++ reference adapter. The 12-bit decoder differs
from JPEG reference by at most one sample per pixel because of IDCT rounding.

## Usage

### Direct functions

```go
import "github.com/cocosip/go-dicom-codecs/jpeg/extended"

// 12-bit monochrome: samples are 16-bit little-endian words.
encoded, err := extended.Encode(pixelData, width, height, 1, 12, 90)

decoded, w, h, components, bitDepth, err := extended.Decode(encoded)
```

`EncodeSimple` and `DecodeSimple` are aliases that take the same arguments.

### Codec interface

```go
c := extended.NewExtendedCodec(12, 90)      // bitDepth 8 or 12, quality 1-100
params := extended.NewExtendedParameters().
    WithQuality(90).
    WithBitDepth(12)
err := c.Encode(ctx, srcPixelData, dstPixelData, params) // codec.FrameSource/FrameSink
```

`NewExtendedCodec` clamps an invalid bit depth to 12 and an invalid quality to
90. `Codec.Encode` rejects source data with `BitsStored > 12`.

### Registry

```go
extended.RegisterExtendedCodec(12, 90) // replaces the registered .51 codec

c, ok := codec.GlobalRegistry().Lookup(transfer.JPEGExtended12Bit)
```

The parameters also accept the names `"quality"` and `"bitDepth"` through
`SetParameter`.

## Measured results

Corpus: [benchmarks/fixtures](../../benchmarks/fixtures), quality 90, from
`go run ./benchmarks -codec jpeg`.

| Case | Raw bytes | Encoded | Max error | MSE |
| --- | --- | --- | --- | --- |
| `mono12-detail` 256×256, 12-bit | 131072 | 27690 | 14 | 7.35 |
| `mono12-smooth` 288×288 frame 0 | 165888 | 5785 | 12 | 0.74 |
| `mono12-smooth` 288×288 frame 1 | 165888 | 7173 | 15 | 1.03 |

## Limits

- The native 12-bit path supports one monochrome component. 12-bit color is
  not implemented; encoding rejects it.
- Eight-bit color input must be interleaved RGB; unlike the baseline codec,
  this codec does not convert packed YBR or planar sources.
- The codec is lossy. Use [JPEG Lossless](../lossless) for UID .57.

## References

- ITU-T T.81: Sequential DCT processes 2 and 4
- DICOM PS3.5 A.4.1: JPEG image compression
- [Validation guide](../../docs/codec-performance-validation.md)
