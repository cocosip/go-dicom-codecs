# HTJ2K (High-Throughput JPEG 2000) Implementation

This package implements the HTJ2K block coder based on **ISO/IEC 15444-15:2019 / ITU-T T.814**.

## Implementation Status

The three HTJ2K transfer syntaxes (`.201`, `.202`, `.203`) are registered by
this package and are production ready. The committed `fo-dicom.Codecs` interop
bundle is checked in CI: every frame must match the reference codestream
byte-for-byte, and the decoded samples must match in all encoder/decoder
pairings.

### Components

1. **MEL (Adaptive Run-Length Coder)** - `../internal/ht/block/mel.go`,
   `mel_spec.go`
   - State machine with 13 states (MEL_E table), Clause 7.3.3
2. **MagSgn (Magnitude-Sign)** - `../internal/ht/block/magsgn.go`
   - Bit-level packing and unpacking, little-endian bit order
3. **VLC (Variable Length Coding)** - `../internal/ht/block/vlc.go`,
   `vlc_tables.go`, `vlc_generator.go`, `vlc_decoder.go`,
   `vlc_reverse_decoder.go`
   - CxtVLC table 0 and 1 from Annex C, forward and reverse decoding
4. **uVLC (unsigned residual VLC)** - `../internal/ht/block/uvlc.go`,
   `uvlc_tables.go`, `uvlc_decoder.go`
5. **HT cleanup pass and quad-pair interleaving** -
   `../internal/ht/block/cleanup_encoder.go`, `cleanup_decoder.go`,
   `quadpair_decoder.go`, `context.go`
6. **Engine** - `../internal/ht/encoder.go`, `decoder.go`, `sample.go`,
   `tile_assembler.go`
   - Quad-based scan order, segment assembly/disassembly, tile assembly

## Technical Details

### MEL Algorithm

The MEL encoder uses a 13-state adaptive run-length coder:

```
State (k): 0  1  2  3  4  5  6  7  8  9  10 11 12
Exponent:  0  0  0  1  1  1  2  2  2  3  3  4  5
```

### VLC Tables

HTJ2K uses context-adaptive VLC tables (`CxtVLC_table_0` and `CxtVLC_table_1`) defined in Annex C.

Each entry contains:
- Context value (neighbor significance pattern)
- Rho (significance state)
- Unsigned offset (u_off)
- E_k value
- Codeword (little-endian)
- Code length

### HT Segments

HT code-blocks contain three byte-streams:

1. **MagSgn**: Magnitude and sign bits (grows forward)
2. **MEL**: Run-length coded symbols (grows forward)
3. **VLC**: Variable-length codes (grows backward)

## Usage Example

```go
import (
    "context"

    "github.com/cocosip/go-dicom-codecs/jpeg2000/htj2k"
)

// src implements codec.FrameSource; dst implements codec.FrameSink.
params := htj2k.NewHTJ2KLosslessParameters().WithNumLevels(5)
c := htj2k.NewLosslessCodec() // .201

err := c.Encode(context.Background(), src, dst, params)

// Decode into out, another codec.FrameSink; nil selects the codec defaults.
err = c.Decode(context.Background(), dst, out, nil)
```

Constructors: `NewLosslessCodec()` for `.201`, `NewLosslessRPCLCodec()` for
`.202`, and `NewCodec(quality)` for `.203` (quality 1-100, 80 by default).
`NewHTJ2KParameters()` and `NewHTJ2KLosslessParameters()` expose code-block
dimensions and the number of wavelet decomposition levels.

## Limits

- Mono, RGB, and YBR inputs at 8 and 16 bits, signed and unsigned, are covered
  by the committed interop bundle.
- `.201` and `.203` use the HT-aligned RPCL default; `.202` forwards the
  configured LRCP, RLCP, RPCL, PCRL, or CPRL progression order.
- The engine lives under `jpeg2000/internal/ht`, so only this package's codec
  adapters are importable by other modules.

## Testing

Run `go test ./jpeg2000/htj2k/...` from the repository root for package tests.
For the local HTJ2K encode/decode matrix, run `go run ./benchmarks -codec htj2k`.
See the [performance guide](../../docs/codec-performance-validation.md) for
the optional native comparison.

## References

- **ISO/IEC 15444-15:2019**: Information technology — JPEG 2000 image coding system — Part 15: High-Throughput JPEG 2000
- **ITU-T T.814 (06/2019)**: Same standard, ITU-T designation
- **HT engine**: Reference C++ implementation by Aous Naman
- **reference 2.5+**: Includes HTJ2K decoding support

## License

MIT, same as the parent project.
