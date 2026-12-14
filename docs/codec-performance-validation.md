# DICOM Codec Performance and Validation

## Run the benchmark

Build from the Go repository root. The executable embeds the 23 DICOM files
from [benchmarks/fixtures](../benchmarks/fixtures) and can run from any working
directory.

Run performance measurements locally. The GitHub Actions build, test, lint,
and release jobs target the library and example packages.

```powershell
$env:CGO_ENABLED = '0'
$env:GOCACHE = Join-Path $PWD '.cache/go-build'
New-Item -ItemType Directory -Force .cache/benchmarks | Out-Null
go build -buildvcs=false -o .cache/benchmarks/dicom-codec-bench.exe ./benchmarks
$bench = '.cache/benchmarks/dicom-codec-bench.exe'
$streams = '.cache/benchmarks/streams'

& $bench -streams $streams > .cache/benchmarks/go.csv
& $bench -codec jpeg -streams $streams
& $bench -codec j2k-lossless -case mono12-detail -runs 9 -streams $streams
```

`-buildvcs=false` keeps the module version out of the build info. Without it a
`go build` stamps a VCS pseudo-version, the default JPEG 2000 and HTJ2K `COM`
marker text changes, and the encoded hashes stop matching the pinned values in
`benchmarks/interop_test.go`. That text is a parameter, not a constant:
`WithComment` on any JPEG 2000 parameter type replaces it, and an empty value
falls back to `jpeg2000.DefaultComment()`, which reads the module version.

`-fixtures` optionally selects a local directory with the same fixture names.
`-codec` accepts a family
(`rle`, `jpeg`, `jpegls`, `jpeg2000`, `htj2k`) or an individual profile
listed in the [matrix](../benchmarks/main.go). `-case` accepts a DICOM
filename stem. The default matrix has 47 frame operations across 12 profiles.
It covers grayscale, RGB, palette, odd dimensions, signed samples, 8- to
16-bit precision, both selected frames of `mono12-smooth`, JPEG-LS RGB encode
rows, and line-interleaved JPEG-LS reference streams.

Each operation gets one warm-up and `-runs` timed samples by default. Every
sample is a single codec call, timed the way the C/C++ adapter times its own
calls, and the storage a decoder grows is carried into the next call so
allocation is not measured as codec work. The CSV records nanoseconds per call,
the median, the sample times, and SHA-256 for the input and output. File I/O,
DICOM parsing, per-call input copies and output setup, hashing, and correctness
checks happen outside the timers. Go calls the codec's frame API directly.

### Extract a fixture's pixel data

The fixtures are reduced DICOM datasets, not raw frames: each holds the pixel
module and the selected full frames. `frames` writes the payload the matrix
feeds to a codec, through the same loader the benchmark uses
([`benchmarks/frame.go`](../benchmarks/frame.go)), so its SHA-256 equals the
`input_sha256` column of the CSV and the `frame_sha256` entries of the extraction
manifest:

```powershell
& $bench frames -case mono12-smooth -out .cache/benchmarks/frames
mono12-smooth f0 288x288x1 stored=12 allocated=16 signed=false photo=MONOCHROME2 compressed=false bytes=165888 sha256=0689de05…
mono12-smooth f1 288x288x1 stored=12 allocated=16 signed=false photo=MONOCHROME2 compressed=false bytes=165888 sha256=d0a8050a…
```

`-frame` selects one fixture frame index; without it every frame is written to
`<case>-f<index>.bin`. The payload keeps the benchmark's conventions: packed
little-endian samples in the frame's storage layout, palette cases keep their
indices instead of rendering through the LUT, and an encapsulated fixture
(`ref-*`) yields the compressed codestream itself. The index is the fixture's
own, which is the `frame` column of the CSV, not the DICOM frame number recorded
in `selection.json`. [`examples/extract_pixels`](../examples/extract_pixels) is a
generic demo for an arbitrary DICOM file; it writes frame 0 and renders palette
data to RGB, so it does not reproduce these payloads.

The same bytes can be taken directly in Go, which is what the loader does:

```go
parsed, err := parser.Parse(file, parser.WithReadOption(parser.ReadAll))
pixels, err := pixeldata.FromDataset(parsed.Dataset)
data, err := pixels.Frame(ctx, index)
```

`benchmarkPixelData` in [`benchmarks/frame.go`](../benchmarks/frame.go) adds the
two benchmark-specific rules on top: a palette dataset is read as MONOCHROME2
and then relabelled `PALETTE COLOR`, so the indices survive, and an encapsulated
dataset returns the compressed frame unchanged. A codec receives that slice
as is, so a payload taken this way matches the `input_sha256` of a run.

### How the two sides are configured

Encode settings are named in the profile and mapped one to one by the adapter;
decode settings are each library's defaults, and only the frame layout crosses
the process boundary. The matrix is only comparable while these stay aligned:

- JPEG: quality 90; Baseline is 4:2:2 or gray at the frame's precision,
  Extended is 12-bit 4:2:2, Lossless uses predictor 2, SV1 predictor 1; standard
  Huffman tables with optimized tables off.
- JPEG-LS: `NEAR 0` for lossless and `NEAR 3` for near-lossless, `ILV 0` for
  gray and `ILV 2` for colour.
- JPEG 2000: five decomposition levels (six resolutions), 64x64 code blocks, one
  layer, LRCP, MCT on RGB; reversible 5/3 with rate 0, or irreversible 9/7 with
  the profile's rate. The adapter scales that rate by
  `BitsStored/BitsAllocated` so both sides request the same coded-precision
  budget, and the lossy allocation measures the encoded packets inside the
  threshold search the way the reference's `t2_encode_packets(THRESH_CALC)` does,
  so a layer cannot overshoot its byte target by the packet headers.
- HTJ2K: five levels, 64x64 blocks, one layer, RPCL, reversible or irreversible
  with MCT on RGB. The QCD payload is pinned by the package tests to the value
  the native wrapper emits, so both sides quantize identically.
- COM: a comparison run reads the reference stream's comment and configures this
  encoder with the same text before timing, so lossless JPEG 2000 rows compare
  complete codestreams.
- RLE has no native comparator and is checked by round trip only.

`-reference` takes the C/C++ adapter only; the Rust reference
(`radicom-codecs`) is not wired into this runner. Adding one means giving it the
same asks listed above and a `serve` protocol compatible with
[`compare.go`](../benchmarks/compare.go).

`-rounds` runs the Go and native sides of each case several times and reports
the median over every round's samples. The implementations alternate which side
starts in each round, so both meet the same cache and background-load
conditions. `-rounds 1` reproduces the single-pass behaviour.

Leave the run unpinned. Pinning to a single core bought nothing measurable here:
five repetitions of the same case spread by about a fifth either way.

Frozen decode fixtures supply compressed input for both implementations. The
JPEG-LS cases whose fixture is also encoded generate a codestream before
timing. With `-streams`, the
first run saves those codestreams and later runs reuse them for the same raw
frame. For a before-and-after comparison, keep the corpus revision, stream
directory, build flags, CPU settings, and run count fixed. Compare rows with
the same codec, operation, settings, and input SHA-256. Recheck noisy or
borderline results with a larger `-runs` on the same machine.

## Compare with native codecs

The optional comparison uses the [C/C++ adapter in this repository](../benchmarks/reference/native.cpp), adapted from [radicom-codecs](https://github.com/cocosip/radicom-codecs/tree/8e31a5ed62b9f0cc1b154cc0d45ec6771c557b66/benchmarks/reference). The Go runner starts it once and sends preloaded frames over its binary protocol, and both modes run without .NET.

The adapter reaches the JPEG, JPEG-LS and HT codecs through `Dicom.Native.lib`,
which exports the JPEG, JPEG-LS and HT entry points, and loads
`Dicom.Native.dll` at run time. Only the reference is built here, from its 22 C
sources in the same checkout.

### Build the reference native library

Use the patched tree described in [reference-codec-adjustments.md](reference-codec-adjustments.md). The unpatched library exports `InvokeHTJ2KEncode` and `InvokeHTJ2KDecode` only, so the adapter fails to link on the two `*Frame` symbols.

```powershell
$foCodecs = '<fo-dicom.Codecs checkout>'
git -C $foCodecs switch --detach d026cecda31d5c0946e40e3ae4a4919a06260a66
git -C $foCodecs apply .\htj2k-reference.patch   # Appendix A, saved to a file
$project = Join-Path $foCodecs 'Native/Windows64/build_x64/Dicom.Native.vcxproj'
msbuild $project /t:Rebuild /p:Configuration=Release /p:Platform=x64 `
  /p:PlatformToolset=v143 /p:VCToolsVersion=14.44.35207
$nativeDll = Join-Path $foCodecs 'Native/Windows64/build_x64/bin/x64/Release/Dicom.Native/Dicom.Native.dll'
```

Keep `Dicom.Native.lib` beside that DLL. The project file targets `v143` and the installed Windows SDK, so override the toolset only where that one is missing. Confirm the exports before recording a baseline:

```powershell
dumpbin /exports $nativeDll |
  Select-String 'InvokeHTJ2K.*Frame'
```

### Build the adapter

```powershell
& ./benchmarks/reference/build.ps1 -FoCodecs $foCodecs -NativeDll $nativeDll
$reference = '.cache/benchmarks/native/dicom-native-bench.exe'
Get-FileHash $reference, '.cache/benchmarks/native/Dicom.Native.dll'
& $bench -streams $streams -reference $reference `
  > .cache/benchmarks/compare.csv 2> .cache/benchmarks/compare.log
```

The comparison decodes each encoder's output with both decoders, outside the timed calls. Lossless outputs must reproduce the source pixel bytes. JPEG-LS near-lossless checks a maximum sample error of NEAR=3 for source reconstruction. For lossy JPEG, JPEG 2000, and HTJ2K, the report records maximum sample error and mean squared error; review those and the output sizes alongside the time ratios. Encoded hashes include headers, comments, and padding as returned by each codec. For the two JPEG 2000 families the runner reads the `COM` text of the reference stream and configures this module's encoder with the same text before timing, because `COM` is a parameter, so the byte comparison covers the coded stream instead of each encoder's identity. If a reference stream carries no usable registration prefix, the CSV adds `encoded_bytes_equal_without_com`, which compares the streams with the main-header `COM` segments dropped. The C/C++ adapter has no RLE implementation, so RLE rows have empty native timing columns.

An operation or correctness failure is reported in the CSV and produces a nonzero exit code after the selected cases run. The `mono16-unsigned` and `rgb8-odd` checks require both decoders to reproduce the source bytes from each encoder's stream, and `ref-jpeg-lossless-p14` requires identical decoded pixels from the frozen C/C++ stream.

JPEG-LS byte equality needs the interleave settings the table below records: the adapter encodes color sample-interleaved (`ILV 2`) and the Go encoder does the same. The line-interleaved (`ILV 1`) fixtures `ref-jls80` and `ref-jls81` exercise decoder-only support and are part of the default matrix.

`-case ybr422` runs the packed YBR_FULL_422 encode check. Run it without `-reference`: the adapter only accepts RGB color input for encoding.

### Effective reference settings

The adapter receives the syntax as the last arc of the transfer syntax UID and maps it to one codec call. Each row below is what the reference is asked for, so compare a timing only against a profile whose settings agree with it:

| id | profile | reference call | effective settings |
| --- | --- | --- | --- |
| 50 | `jpeg-baseline` | JPEG reference | lossy mode, quality 90, 4:2:2 color or gray |
| 51 | `jpeg-extended` | JPEG reference | lossy mode, quality 90, 4:2:2 color, 12-bit samples |
| 57 | `jpeg-lossless` | JPEG reference | lossless mode, predictor 2, point transform 0 |
| 70 | `jpeg-sv1` | JPEG reference | lossless mode, predictor 1, point transform 0 |
| 80 | `jpegls-lossless` | the JPEG-LS reference | NEAR 0, `ILV 0` gray and `ILV 2` color |
| 81 | `jpegls-near` | the JPEG-LS reference | NEAR 3, same interleave |
| 90 | `j2k-lossless` | reference | one layer, rate 0, reversible 5/3, MCT on RGB |
| 91 | `j2k-lossy` | reference | one layer, rate 16 mapped to the coded precision (12 for a 12-bit frame in 16-bit storage), irreversible 9/7, MCT on RGB |
| 201 | `htj2k-lossless` | HT engine bridge | reversible, progression `RPCL` (HT engine default) |
| 202 | `htj2k-rpcl` | HT engine bridge | reversible, progression `RPCL`, requested |
| 203 | `htj2k-lossy` | HT engine bridge | irreversible, progression `RPCL` (HT engine default) |

The adapter rejects a frame rather than coding it when the layout is outside what it models: `HighBit+1` must equal `BitsStored`, so no high-bit shift reaches the reference; planar configuration must be interleaved; storage must be 1 or 2 bytes; and a frame carries 1 or 3 samples.

This adapter is a port of the one in radicom-codecs and is configured the same except for the JPEG 2000 layer list: that adapter starts reference at rate 20 with an eight-step ladder because its own encoder writes those layers, while this one asks for a single layer because `j2k-lossy` costs `rate=16; layers=1`. The adapter scales that rate by the coded precision before handing it to reference, because this module multiplies `Rate` by `BitsStored/BitsAllocated`; without the scale a 12-bit-in-16-bit frame would compare a 12:1 budget against a 16:1 one, which is a different coding request rather than a codec difference. Neither passes a progression order except `RPCL` for `.202`, where PS3.5 Section 10.18.1 requires it, so HT engine runs its own `RPCL` default for the two profiles that do not name one.

Use `go_over_reference` per case and direction. The native adapter reports the median of individually timed calls where Go reports the median of single-call samples. Record the adapter and DLL hashes with the report, and compare timings where correctness passes and effective coding settings are aligned. JPEG Baseline and Extended encode with the standard IJG Huffman tables, like the reference encoder, so the profiles leave `optimizeHuffmanTables` off; the AVX2 DCT, IDCT, and color-conversion kernels run on CPUs that support AVX2 and fall back to the scalar paths otherwise. HTJ2K lossy lands on the same effective quantization as the reference — with the `COM` comment aligned its stream matches byte for byte, and its sample error matches — so its size and error are comparable, while its timing stays diagnostic. The former 99-case RLE baseline is available through this document's Git history.

### Interoperability status

The full 47-row matrix on the current tree reports no failing case. Every lossless row decodes to identical samples in both directions (`max=0 mse=0.000`): RLE round-trips, JPEG lossless p14, JPEG SV1, JPEG-LS lossless, JPEG 2000 lossless, and HTJ2K lossless and RPCL. Every encoder row of the four families reproduces the reference bytes exactly (`encoded_bytes_equal=true`), gray and colour alike, including the JPEG 2000 lossy and HTJ2K rows once the `COM` comment is aligned; the 2026-12-08 run measured 26 of 26 reference-compared encode rows identical. Matching Baseline needed the Annex K.3 luminance DC table, the `jccolor.c` fixed-point coefficients, the `jcsample.c` alternating downsample bias, and an empty block past the last pixel column; matching the JPEG-LS colour rows needed the sample-interleaved (`ILV 2`) encode.

The JPEG 2000 lossless encoder also reproduces the reference codestream byte for byte on the benchmark lossless fixtures, apart from the main-header `COM` comment. With the reference's comment supplied as our own, the complete codestreams are identical on `mono12-detail`, `mono14` and `rgb8-odd`; with the default comment the streams differ only inside that `COM` segment. `TestInteropLosslessCodestreamMatchesReference` in `benchmarks/` obtains the reference stream from the native binary and checks both properties, so tile data, pass allocation, packet headers, `Psot` accounting and the MQ flush cannot drift silently. The comment is deliberately not copied into the library default: it names the encoder that produced the stream rather than describing the coded image, and the reference's text changes with its reference version. A comparison run therefore reads the reference stream's `COM` text and passes it to this encoder before timing, so its `encoded_bytes_equal` column covers the coded bytes; the frozen hashes in `benchmarks/interop_test.go` keep the module-version default. Set `DICOM_NATIVE_BENCH` when the adapter is not in the default `.cache/benchmarks/native` location; the test skips when the binary is absent.

Every JPEG decode row is byte-identical to the reference decoder as well (`max=0 mse=0.000`), including the lossy streams. What the earlier matrix reported was a reconstruction gap, not a stream difference, and closing it took three changes. The inverse transform is the JPEG reference's integer islow instead of the faster approximation, with `PASS1_BITS` lowered to one at twelve-bit precision the way `jidctint.c` does to avoid overflow. The decoder expands 4:2:2 chroma with `h2v1_fancy_upsample` before colour conversion. And the YCbCr to RGB conversion rounds like `jdcolor.c`: one `ONE_HALF` bias per channel, with the two green terms summed before their single shift.

The JPEG 2000 lossy rows now use the same measured threshold search as reference: every candidate allocation is re-encoded to count packet bytes, exactly like `t2_encode_packets(THRESH_CALC)`. `mono12-detail` and `rgb8-odd` therefore both match byte for byte, and both decoders agree on every stream. The adapter scales the profile's `rate=16` by the coded precision before calling reference, because this module multiplies `Rate` by `BitsStored/BitsAllocated`; a twelve-bit frame in a sixteen-bit container therefore asks the same coded-precision rate on both sides.

HTJ2K is byte-identical to the reference as well. All three profiles encode `RPCL` in both implementations and each side writes the same bytes for `.201` and `.202`. Matching the zero-bit-plane tag tree, the packet headers and the tile-part `Psot` accounting made the complete streams agree: with the `COM` comment aligned every encode row is identical, including the `htj2k-lossy` rows, whose sample error also matches. With the default comment the streams differ only inside that `COM` segment.

## Performance acceptance baseline

Correctness checks gate a case first. Timings then pass or fail on a three-step
ladder that is the same for every family and both directions:

- **`1.10` is the target.** A case at or below it is done.
- **`1.20` is acceptable** only where `1.10` does not prove reachable for that
  case, and the report says which rows those are.
- **`1.30` is the floor.** No case may exceed it, and no family-level exemption
  softens it: a case above `1.30` blocks a release.

The lossy rows of JPEG 2000 and HTJ2K are gated like the lossless ones. RLE has
no native comparator and carries only the correctness gate. Measure with
`-runs 9 -rounds 5`, and re-measure a case that lands within ten percent of a
ladder step with more samples before recording it.

### Repeat the case and alternate the sides

The host carries other work, and a batch drifts by up to 10% between runs, which
is larger than most of the remaining gaps. `-rounds` repeats each case and
alternates which implementation starts, so first-run warmth cannot favour
either side:

```powershell
& $bench -codec jpeg -runs 9 -rounds 5 -streams $streams -reference $reference
```

Take the median over every round's samples. Absolute medians from different
batches are not comparable, so compare runs that used the same flags.

| Family | Native reference | Target | Acceptable | Hard floor |
| --- | --- | ---: | ---: | ---: |
| RLE | none | n/a | n/a | n/a |
| JPEG | JPEG reference | 1.10 | 1.20 | 1.30 |
| JPEG-LS | the JPEG-LS reference | 1.10 | 1.20 | 1.30 |
| JPEG 2000 | reference | 1.10 | 1.20 | 1.30 |
| HTJ2K | HT engine | 1.10 | 1.20 | 1.30 |

The `1.40`/`2.40`, `1.20`/`1.30`, `3.05`/`2.30` and `5.00`/`5.40` interim
ceilings this table used to carry were regression bounds derived from the
2026-12-04 baseline, whose quantised wall clock overstated this module's cost.
They are withdrawn: they described how far each family had already been allowed
to drift, not an acceptable result, and reading them as a budget lets a codec
five times slower than its reference pass as "within ceiling". The status of
every case against the bar above is recorded in the
[2026-12-14 report](#2026-12-14--jpegls-mono-decode-reader-state-hoist): six
cases exceed `1.30` and eight more sit between `1.20` and `1.30`, all of them in
the JPEG 2000 and HTJ2K tiers plus the colour JPEG-LS decode rows.

The 2026-12-04 run was the baseline these interim ceilings came from. Worst
measured ratio per family and direction across five runs of that baseline: JPEG
1.02/0.95, JPEG-LS 1.13/1.29, JPEG 2000 2.49/1.73, HTJ2K 4.13/4.21. The JPEG figure
reflects the AVX2 IDCT, color-conversion, and quantizer work plus the Extended
standard-table alignment; the JPEG-LS figure reflects the inlined scan
loops, pooled sample buffers, bulk scan extraction, batched bit output, a
contiguous context table, a bit writer that stays inline, a run-mode encoder
that no longer refetches all four neighbours per component per run pixel, a
nine-range gradient table fill, a reciprocal multiply in place of the
near-lossless divide, a branchless error unmap, a four-wide run fill, and a fast
sample-interleaved (ILV 2) decode path that is 2.17x faster than the generic one.
The decode rows additionally keep a padded right neighbour and derive the
`k = 0` error correction with a shift instead of a data-dependent branch.
JPEG 2000 moved from 2.73/2.04 to 2.49/1.73: both T1 directions now work on the
same three-bits-per-row column words with one candidate mask per column instead
of a per-coefficient flag field, the MQ encoder keeps its interval, code
register, and state transitions in registers for one decision, and the pixel
interleave computes the clamp range once per frame. The codestream stays
byte-identical across those changes.
HTJ2K decode moved from 52x to 4.5-6.4x once a per-code-block
table build was deleted.
RLE has no native comparator, so it carries only the correctness and change
gates. The HTJ2K ratio is still noisy because the native call is below a
millisecond, but the Go side no longer dominates the host's run-to-run spread.

Parity status: JPEG meets the `1.15` parity target on every row of the matrix,
in both directions and byte for byte. The worst rows sit just under the line:
twelve-bit Extended encode at `1.00` and 4:2:2 decode at `0.99`. 4:4:4 decode is
`0.73`, twelve-bit Extended decode `0.71`, lossless p14 decode `0.80`, SV1
decode `0.90`, and the remaining encode rows run `0.26` to `0.97`. Matching
the JPEG reference's reconstruction had to replace the fast inverse transform and the
duplicate-chroma colour path; both came back as AVX2 kernels that run the same
islow arithmetic and the same `ONE_HALF` rounding as the scalar code, and the
package tests pin each kernel against its scalar twin. 4:4:4 decode also gained
from the decoder no longer running the inverse transform on flat blocks (88% of
the blocks in that fixture carry only their DC coefficient). JPEG-LS holds
`1.13` encode and `1.29` decode over five
runs on an idle core; the colour rows spread by roughly ten points
across those runs, which is the host, not the decoder. The `1.20` acceptance
threshold is met by all six encode rows and by the twelve-bit lossless decode
row at `1.18`. The other five decode rows measure `1.15` to `1.29`: the
sample-interleaved eight-bit colour rows at `1.15-1.16` lossless and
near-lossless, the line-interleaved colour rows at `1.22-1.29`, and the
twelve-bit near-lossless row at `1.29`. Decode therefore carries a temporary
`1.30` ceiling, one ten-percent step above the target, and goes back to `1.20`
when three consecutive reports put those rows at or below `1.30`.

The remaining gap is the sample loop alone, and the four ways to close it that
were measured on this host all lost: a per-`k` table for the short Golomb
codes, which is how the JPEG-LS reference decodes them, ran 8-16% slower because the inline
unary read already costs the same; caching the Golomb parameter in the context
was 4-5% slower than deriving it from the bit lengths of A and N; and the
branchless bias update and the branchless near-lossless wrap were no faster
than the branches the predictor already learns. Decoding straight into the
output instead of two separate row buffers was within noise. What did pay off
is the bit cache living in loop locals instead of reader fields, a run-length
prefix consumed through a step table, and the run fill finishing with one
overlapping 64-bit store instead of a byte loop; together they moved the
line-interleaved colour rows from `1.31-1.39` to `1.28-1.35` and the
twelve-bit near-lossless row from `1.28` to `1.27`.

Two further the JPEG-LS reference designs were ported and measured on the same harness and also
lost: decoding a short Golomb code from a one-byte peek through a generated
table, which is what `golomb_lut` does in the reference decoder, ran `3-4%`
slower because the 64-bit cache already consumes the whole unary prefix with one
`LeadingZeros64`; and the reference's loop-shaped Golomb parameter search, which
it prefers for the decoder on the grounds that the predictor speculates on `k`,
ran `9%` slower than the pair of bit-length counts. What did pay off is giving
the previous row one padded right neighbour so the last sample needs no line-end
test, and deriving the `k = 0` error correction from a shift of `2B+N-1` instead
of a data-dependent branch; the reference decode rows improved about two percent.
The decode rows then gained the most from the scanner's own garbage rather than
from its sample loop. The scanner copied the unstuffed scan into a buffer as
large as the compressed frame, which is a large-object allocation that the
runtime hands out zeroed, and the runs decode in one process so that
garbage shares a heap with every earlier case. Recycling that buffer between
decodes took the two reference streams from `1.49` and `1.40` to `1.22-1.29`
and the remaining rows to `1.15-1.29`. Running the same suite with `GOGC=off`
measures the same drop, which confirms the cost was collection, not the copy;
the codec's own allocation now sits at a twenty-kilobyte context table per
decode.

The decoder then took the reference's zero-error fast path. When `A <= N` the
Golomb parameter is zero, so the commonest symbol is a single bit, and at
lossless a two-bit peek also covers `-1`; neither moves the bias, which means
the general reader and the whole correction block are skipped. The
near-lossless decode rows moved `4` to `9` percent (`ref-jls81` `1.27` to
`1.21-1.22`, near `rgb8-odd` `1.27` to `1.23-1.25`) and lossless `ref-jls80`
measures `1.25-1.32` against a `1.30` ceiling, so that row straddles it from run
to run. The lossless RGB decode rows still sit at `1.34-1.38` and the encoder's
`rgb8-odd` row at `1.21`, so the family does not yet reach its parity target;
the remaining work is the encoder's own zero-error path. A structural port of
the reference was measured and reverted: sentinel columns, byte row buffers, two
gradient lookups per sample, and one table read for the three unit-Rice symbols
of a pixel together ran `3` percent slower on the RGB decode row, so the
residual gap on that loop is code generation rather than the algebra it
computes. Every row stays byte-identical to the reference in both directions.

JPEG 2000 remains the widest gap: decode is `2.35` to `2.44` and encode `2.23`
to `2.87`, against the reference's SIMD wavelet and its hand-scheduled EBCOT coder.
The profile is roughly a third MQ and T1 decode, a second T1 in both
directions, and the rest wavelet and packet overhead. Two changes are in this
report: the 5/3 transform now allocates one scratch buffer per 2D pass instead
of one per row and column and no longer copies rows through a staging array,
which took lossy decode from `3.17` to `2.82`, and the T1 zero-coding and
sign context derivation now goes through one 256-entry index table on the
packed neighbourhood bits instead of eight branches per coefficient. The
context change alone took `15-20%` off both directions: lossless encode
`3.88` to `3.25`, decode `2.89` to `2.68`, lossy encode `2.59` to `2.14`.
The encode pipeline then lost its whole-tile copies: the 5/3 transform runs
in place on the tile buffer instead of on a duplicate, and the subband
descriptors now point into the transformed tile with its full row stride, so
each band is read straight into its code blocks instead of being copied out
first. That removed two full-tile allocations and copies per encode and took
the rows to `2.09-3.19`. The packet path then stopped rebuilding its scratch
per packet: one header bit writer lives for the whole tile and copies its bits
out on flush, the code-block inclusion slice and the packet body are sized from
their totals instead of growing, the tag-tree sort is skipped once a precinct is
already ordered, and the band-ordered precinct list reuses one buffer. Lossy
decode is `2.57` and the lossless encode rows fell to `2.63-3.01`, a `2-7%` gain
that comes almost entirely out of the allocator, which was still taking fifteen
percent of the encode profile.
Decode then lost its per-code-block T1 decoder: one padded coefficient and flag
block serves every block of the tile and is cleared for the next one, which
removed thirty-nine percent of the decoder's allocations and took the lossless
decode row from `2.57` to `2.44`. The three EBCOT passes in both directions now
keep the flag array, the coefficient array and the MQ coder in locals, walk each
stripe with a running index instead of recomputing `y*paddedWidth`, bound the row
loop with `min(4, height-k)`, and fold each sample's flag updates into one store;
that took another `4-6%` off the lossless encode rows (`2.63-2.87`) and about one
percent off decode. An inlined majority-interval MQ fast path at the pass call
sites was measured and rejected: the extra branch cost `3-4%` more than the call
it saved.
The MQ decoder itself is already at the reference's cost: the package benchmark
measures `2.0` ns per decision in isolation, so what is left in the passes is the
spec-mandated walk of every coefficient in three passes per bitplane, where the
skip test alone takes `9.6%` of the frame. Three attempts to cut that were
measured and rejected: keeping the interval registers in loop locals in `Decode`
and `renormd` (neutral, `1.00-1.01`); hoisting the clamp bounds and the signed
wrap out of the final pixel-interleave loops and adding a mono fast path
(neutral, `0.99-1.00`), which says the sample stores rather than the bounds
arithmetic dominate that conversion; and merging the leading UVLC codeword pairs
of a quad into one writer call, which is not bit-exact against the reference
wrapper because its bit-stuffing rule depends on where a write starts. Running
the family with `GOGC=off` changes nothing either (decode `2.43-2.49`, encode
`2.23-3.26`), so allocator traffic is not what separates it from reference; the
gap is a scalar pass loop measured against a coder the reference builds from its
own vector kernels.
The block layout then moved to what both references use. A column of four rows
now shares one flag word, with each row's sixteen bits in their own field, and
the coefficients of a stripe are stored contiguously instead of by padded row.
The three decode passes test a column with one load and one branch instead of
four, the flag array is a quarter of its former size so a `64x64` block's flags
stay in cache while the passes walk them, and the cleanup pass answers the
run-length question for all four rows with one masked word test. Paired
alternating runs put lossless decode at `0.88-0.90` and `0.91-0.96` of its
former time, and the decoder's output is unchanged bit for bit: the frozen
codestream comparisons and the reference reconstruction checks still pass.
The encoder followed with the same layout in all three passes and no longer
allocates its coefficient and flag block per code block: `Reset` clears and
reuses the two buffers, so `Encode` and `EncodeLayered` load the caller's
coefficients into the stripe layout in place. That took `rgb8-odd` encode to
`0.83-0.87` and `0.91` of its former time and left the lossless rows at
`0.90-0.97`, with every frozen encoder-bytes comparison still matching.
Block encoders are now recycled through a pool as well, so a tile's code blocks
share a handful of coefficient and flag buffers instead of allocating about
`26` KB per block; the paired runs put that at `0.99-1.02`, which is inside the
noise of the host, and the frozen adapter-bytes comparison confirms a recycled
encoder carries no state from the block before it. Together the two layout
changes moved the family from `2.05-2.81`/`2.31-2.35` to `1.93-2.78`/`2.00-2.09`
on a quiet host.
All three passes in both directions then test the column word once for work
before walking its rows: a column where no row has a significant neighbour, or
where every row is already significant, or where every row is already coded in
this bit-plane, is skipped with one compare instead of four field extractions
and branches. Paired runs on a quiet host measured `0.97-0.99` on decode and
`0.95-0.99` on the encode rows, and the frozen codestream and encoder-bytes
comparisons are unchanged.
The separable transform then stopped gathering one column at a time. A column
walk touches one cache line per row and uses four bytes of each, so
`jpeg2000/internal/waveletcol` gathers sixteen columns at once, transforms each
line, and writes the block back; that keeps every line it fetches in use. The
isolated column pass measured `22-40%` faster on `64x64` and `256x256` subbands
with a `1024`-element stride, both directions and both kernels, and the paired
decode runs measured `0.93-0.96` on the lossless and lossy rows. Encode is
neutral in the paired runs even though its own column pass is the same speedup,
because the transform is a small share of that path. HTJ2K shares the kernels
and stays inside its own noise.
HTJ2K encoding carried the same problem in a worse form: a fresh block encoder
was built per code block, so every block allocated its sign/magnitude word
array, three codeword writers, two per-column context arrays and a coefficient
copy. Those now come from a pooled block encoder that keeps its scratch, from a
pool of code-block coefficient buffers, and the component planes are reused
across the frames of one call. Encoding the same 400 frames allocated 6.68 GB
before and 4.20 GB after, the collector's background sweep and its lock traffic
left the profile's top entries, and the paired runs measured 0.95/0.93/0.92 on
the three encode rows.

HTJ2K decoding had the mirror-image cost: every tile allocated a sample plane
per component, every decode allocated a full image plane per component, and both
were dropped for the collector. They now come from a plane pool: a tile's
samples return once the image has copied them, and the image planes return once
the caller has taken the pixels out. Paired runs measured 0.90/0.93 on the
lossless row, 0.93/0.85 on the RPCL row and 0.95/0.99 on the lossy row, with
every interop comparison still exact.

A rate-only profile then turned out to be silently lossless. The codestream was
truncated to a byte budget only when an encode had more than one layer or an
explicit `TargetRatio`, so a single-layer rate ladder, which is how the lossy
profile expresses one layer at a fixed compression ratio, skipped the allocation
entirely and kept every coding pass. `rgb8-odd` produced 44450 bytes against a
12193-byte reference and `mono12-detail` 46434 against 6100, with a peak error of
`2` where the reference sits at `63`: the encoder compressed 2.8 to 1 while the
profile asked for 16 to 1. The four allocation gates now share one predicate
that also accepts a rate ladder and leaves a lossless encode on the
pass-everything path, and the two rows came back at 12296 and 8129 bytes, the
second exactly the 16-to-1 budget of the sixteen-bit container, at `max=26` and
`max=53` against the reference's `26` and `63`. reference reconstructs both
streams to the values this package reconstructs, apart from the `max=2` inverse
9/7 rounding the lossy colour row already carried, the frozen codestream hashes
carry the new outputs, and every lossless row is byte for byte what it was.

Six allocation changes then moved the table without touching a codestream byte.
The encoders borrow their component planes and the column transpose scratch from
the existing scratch pool instead of the heap, the colour transform runs in
place, the cleanup decoder stopped clearing a block it overwrites, and
`ResetState` resets both packet tag trees instead of dropping them, which had
rebuilt every precinct's tree on each rate-control pass. That last change alone
took about eleven percent off the JPEG 2000 mono encode locally and cut allocations
per operation from `52586` to `19144`. Re-measured on an otherwise idle host
afterwards, JPEG 2000 encode sits at `1.70-2.29` and decode at `1.47-1.56`,
HTJ2K encode at `3.01-3.64` and decode at `3.11-3.97`. The outlier note still
holds: the `htj2k-lossy` encode and RPCL decode rows that once read `7.35` and
`5.66` open with hundred-millisecond samples while the host is busy, and
`GOGC=off` moves them by less than their own run-to-run spread.

What remains is work no allocation change reaches. Profiling puts about `60`
percent of JPEG 2000 decode in tier-1 context modelling and the arithmetic
coder, both serial by construction: the MQ decoder already reads Qe, the MPS and
both next states from one packed table entry per decision, so the headroom is in
the coding passes rather than the coder. HTJ2K spends about half of decode in
the cleanup block loop and a quarter in the column wavelet pass, of which the
transpose alone is a seventh, while a third of encode sits in the matching quad
loop. Those vectorize only across quads or columns, which is what the
`radicom-codecs` Rust reference does with eight-lane AVX2 kernels. Trimming
allocation moved the matrix `4-13` percent and cannot close the rest.

Five further changes measured as no-ops or regressions and were reverted, so a
later pass need not retry them. Unstuffing the MagSgn segment into 32-bit
payload words once, as the `radicom-codecs` reference does, reproduced the
decoded pixels exactly but moved nothing: the cost sits in assembling each
field, not in the byte reader. Pre-sizing the codestream buffer to the raw
sample bound was `1.8` percent slower because the entropy-coded stream is far
smaller than that bound. A `16x16` tiled transpose for the column gather was
`5.4` percent slower: the plain gather already keeps all sixteen destination
lines hot, so tiling only adds a copy. Hoisting the sample clamp bounds out of
the pixel de-interleave loop changed nothing, which the compiler had already
done. Folding the DC level shift into the classic encoder pass changed nothing
either, because tier-1 dominates that path: the same fusion is worth three
percent on HTJ2K, whose per-frame cost is a third as large.

The column gather is the one place where the instruction count rather than the
memory traffic was the limit: the three attempts above all stalled on cache
behaviour, while transposing a `4x4` tile per kernel call moves the same data
with four times fewer instructions and took HTJ2K decode `7.6` percent and the
lossy 9/7 path `5.7` percent locally. The assembly uses the VEX forms the other
amd64 kernels in this module already use, moves bit patterns only, so it applies
to `float32` planes unchanged, and keeps a pure Go fallback for other builds.

The inverse 5/3 lifting cannot write back in place, which fixes the shape of any
further column work: it emits outputs at rows `i` and `i+1` in increasing order
while it still has to read `in_even[j]` and `in_odd[j]` ahead of that, and an
eight-sample walk shows row 3 being overwritten at the second step and read
again at the fourth. The scratch buffer is therefore required, and because the
tiled scatter needs all sixteen columns contiguous, the copy back into the
gathered block is required too. Only the arithmetic inside the lifting is left
to vectorise, four columns at a time, with the lane layout the tile transpose
already produces.

That last step is the one with a design worth writing down. Gather as now, but
call the tile transpose with a destination stride of four, which lays sample `y`
of four neighbouring columns out as four consecutive `int32`; a lane then holds
one sample across four columns, and the lifting becomes `PADDD`, `PSUBD` and
`PSRAD` on that lane, six instructions per output pair instead of twenty-four.
The four lanes share their loop bounds because every column of a group has the
same height, and the odd and short widths stay on the scalar path, so the kernel
only has to cover the `width > 2` main loop of each parity. Verification is the
same as for the transposes: the wavelet tests, the adapter round trip and the
frozen interop hashes all pin the reconstructed pixels, so any lane slip shows
up before a measurement is taken.

HTJ2K was the reverse case: a twelve-percent profile entry
turned out to be a 1024-entry lookup table for each VLC context, rebuilt by
every `VLCDecoder` construction although nothing reads it. The tables were
dead, and deleting them together with the log-only analysis test that
exercised them cut decode eightfold, which moved the ratio from `43-52` to
`3.9-5.4`. Recycling the
per-code-block wavelet scratch, the magnitude array, and the 5/3 sample
buffer, which is now transformed in place instead of copied, took another
tenth of the frame, and the magnitude decode now runs four constant-shift
kernels instead of one function that took the sample position as a parameter,
which drops the struct return and the argument shuffle from every significant
sample. The encoder shared the JPEG 2000 data-flow fix, and its per-quad
sample preparation is now a single four-iteration loop instead of four calls
through five parameters, which took its worst encode row from `5.44` to
`4.82`. The irreversible path then lost its per-line copies: the inverse 9/7
transform lifts the two halves of a line in place against a caller scratch,
so it no longer allocates two halves and an interleave buffer per line, and
the forward 9/7 transforms contiguous rows directly. That took the lossy
decode row from `6.0` to `5.4`. Its decode ceiling is therefore tightened
from `60.0` to
`7.25`; a ceiling at the old defect no longer catches regressions. HTJ2K
parity (`2.00` encode, `3.00` decode) needs
the same work as JPEG 2000: scalar MagSgn, UVLC, and MEL loops plus a 5/3
inverse kernel that can vectorise, measured against the HT engine's SIMD decoder.
The encode path then stopped paying for two full-component copies: a tile that
covers the whole component is transformed where it already lies, because the
5/3 forward runs in place and the component is never read again, and the quad
preparation returns its significance mask and exponent maximum instead of
writing through pointers, which lets the exponent and magnitude scratch arrays
live outside the quad loop. Together they took `4-6%` off the encode rows
(`3.94-5.24` from `3.96-5.41`) and left decode at `3.97-5.02`. The remaining
encode cost is the EBCOT block coder at `53%` of the frame, `27%` of it in
`mallocgc` for the per-code-block coefficient and word buffers, and the 5/3
forward at `15%`; both need the manual unrolling the C implementation gets from
its SIMD kernels.
The irreversible path then stopped paying for rounding it does not need on this
target: the float32 add, subtract and multiply helpers kept an explicit
`Float32bits`/`Float32frombits` round trip so the ARM64 backend could not
contract a multiply and an add into a fused multiply-add, and on the other
backends that round trip is two register moves per operation. Splitting the
helpers by architecture left the ARM64 behaviour intact and took the lossy
decode row to `0.89-0.92` and the lossy encode row to `0.92-0.97`, while the
lossless rows did not move because they never enter the float path. The
deinterleave step of the forward transform now also reuses one caller scratch
per 2D pass instead of allocating a line buffer per transform, which is worth
another `2-9%` on the lossy encode row. What is left of `ref-htj2k-lossy`
decode is `inverse97_1D` at `17%` and the block decoder at `33%`.

Ten rounds in, JPEG 2000 (`2.35-2.81`, now `1.88-2.73`/`2.01-2.04`) and HTJ2K (`4.08-4.88`) are still far
from their parity targets (`1.20`, and `2.00`/`3.00`), and the work now points
at the same three reference advantages rather than at anything left undone in
this implementation. reference and the Rust reference keep the entropy coder
state in registers by expanding the decode step as a macro inside the pass
loop; porting that as a value form here, where the interval registers ride in
the caller's loop and the decoder struct is only touched by the refill path,
measured `20%` faster per decision in isolation and exactly neutral inside the
passes, because the surrounding flag and coefficient work already hides the
decision cost. Both references also pack the four rows of a column into one
flag word whose bit positions line up with the zero-coding table so that a
stripe can be tested with one load, and both lay a stripe's coefficients out
contiguously; this implementation keeps a flag word per coefficient and a
row-major block, which costs three extra flag loads per column but keeps the
context derivation branch free, and the measured line profile puts those loads
at `1.5%` of the frame. The rest is SIMD: the HT engine's MagSgn, UVLC and MEL loops
and the reference's wavelet kernels are vectorised.

Per the relaxation rule, the interim ceilings for these two families track the
measured worst row of that round with about ten percent of headroom - JPEG 2000
`3.05`/`2.30` and HTJ2K `5.00`/`5.40`, down from `4.25`/`3.75` and
`7.25`/`7.25` - so a regression is still caught while parity stays the goal.
Those ceilings are withdrawn; see
[Performance acceptance baseline](#performance-acceptance-baseline). Both
families are held to `1.20`, with `1.30` as the hard ceiling.

Both families gained from masking shift counts: Go defines a shift by the full
width as zero, so a shift whose count is not a constant compiles to a guarded
sequence (`SHL`, `CMP $64`, `SBB`, `AND`) and the entropy loops carry five to
seven such shifts per sample. Masking the count with `63` leaves the value
unchanged and drops the guard. The AVX2 IDCT lost the twenty-eight register
moves that shuttled its two passes through Y0-Y7 so the transposes could use
Y8-Y15 as scratch; eighteen of them were dead, and the kernel is bit-exact
against the pure-Go IDCT after the change. The decoder also stopped running that
kernel on the blocks whose scan carried no AC coefficient, which is most of a
quality-90 frame. The twelve-bit Extended encoder also gained a
correctness fix: the IJG luminance tables stop at AC category ten and DC
category eleven, twelve-bit coefficients exceed both, and the missing code was
written as a zero-length code, which desynchronised the stream for this decoder
and for the reference alike. The encoder now falls back to tables built from
the stream's own statistics, and its output is byte-identical to the reference
again (`mono12-detail`: 27690 bytes, sha256 `67bc60d7...`).

The colour decode rows came down from 1.60-1.65 in four steps: eight-bit scans
moved to byte row buffers (one byte per sample instead of an int, so the three
row buffers of a 512-wide scan shrank from 24 KiB to 3 KiB), the interleaved
output moved to an SSSE3 kernel that takes sixteen pixels per iteration (nine
`PSHUFB`, six `POR`, scalar tail, pure-Go fallback), the decoder now writes into
destination storage lent by the frame sink instead of allocating a frame per
call, which is what the native reference does with the JPEG-LS reference, and the Golomb
parameter comes from the bit lengths of A and N instead of a cached value that
had to be adjusted per sample. What is left is the sample loop itself, which
codes three components at the same per-sample cost as the mono rows, against a
templated C++ decoder that the Go compiler does not match instruction for
instruction. The host shows roughly 10% run-to-run spread on those rows;
JPEG 2000 needs SIMD kernels to close its 3-4x scalar gap and HTJ2K needs a
vectorised MagSgn/UVLC path for the last 2x. Lower an interim ceiling after
its family meets the parity target in three consecutive reports.

### AVX-256 return paths and decoder packing (2026-12-07)

A pass on this host found a cost outside the algorithms: the AVX2 kernels that
write YMM registers (`PrepareQuadPair`, `DecodeMagSgnGroups`, `ConvertMono16`
and `ConvertInt32ToFloat32`) returned with the upper halves dirty and no
`VZEROUPPER`. The Go compiler writes a legacy-SSE zero register immediately
after such a call, so every return paid an AVX-SSE transition. `PrepareQuadPair`
a hundred times the cost of an inlined call in isolation, and an eighth after
`VZEROUPPER`; the other
three kernels got the same instruction on every return path and now match the
float kernels, which already ended in `VZEROUPPER`. The frozen encoder bytes and
the reference-stream decode hashes are unchanged.

The Classic decoder's grayscale and interleaved output now goes through the
`j2ksimd` packers the HT decoder already used (`ConvertU8`, `ConvertU16` and the
`Interleave*` kernels, with a scalar tail for fewer than four pixels), replacing
the scalar `clampSample` loops. `pixelRange` keeps the old signed mapping exactly
- the level shift and the 16-bit truncation become add, clamp and mask - so
signed and unsigned fixtures still decode to the same bytes. The four EBCOT
passes then keep the visited and refined bits of a column in a register and OR
them into the column word once; those bits sit outside the nine-bit
neighbourhood window, so no context lookup can observe them early. The Classic
encoder converts one component at a time, hoisting the plane and the signedness
test out of the sample loop.

Measured with `-runs 9 -rounds 5` and the native adapter, median of three
batches on this host: JPEG 2000 lossless encode `1.20-1.34`, lossy encode
`1.20-1.28`, decode `1.10-1.17`; HTJ2K encode `1.16-1.28`, decode `1.25`
lossless and `1.76` lossy. Every lossless row still reconstructs identical
samples, every decoder pair still agrees, and the JPEG 2000 lossless codestream
still matches reference apart from the `COM` comment. JPEG 2000 encode remains
above its `1.20` parity target; the profile puts about 85% of that frame in the
scalar Tier-1 passes, so allocation and output conversion are no longer the
limit.

### HTJ2K decoder buffer reuse (2026-12-07)

A follow-up pass removed work the JPEG 2000 decoders did around the block
coder. Both engines now pack the frame into destination storage lent by the
frame sink (`GetPixelDataInto`, wired through `dicomcodec.DecodeFrames`)
instead of allocating a frame per decode, the contract JPEG-LS already used.
Undecoded code blocks leave their coefficient plane nil and `assembleSubbands`
skips them, because the destination subband plane arrives zeroed. A packet body
is one contiguous run of the tile data, so the packet decoder now points at it
instead of copying it through a `bytes.Buffer`, and the per-code-block packet
map is keyed by a `{resolution, index}` struct instead of a formatted string.

Medians of three batches: HTJ2K lossless decode `1.21` to `1.04`, RPCL `1.27`
to `1.07`, lossy `1.72` to `1.52`; JPEG 2000 lossless decode `1.16`, lossy
`1.15` to `1.07`. HTJ2K encode and the JPEG 2000 encoder are unchanged. Every
lossless row still reconstructs identical samples, the frozen decode hashes
and the reference codestream comparison still pass, and the full test suite is
green.

### 5/3 inverse row kernel (2026-12-07)

The 5/3 inverse transform already ran its cas0 columns on the AVX2 quad kernel,
and the forward transform ran its cas0 rows on `Forward53Cas0Row`, but the
inverse row pass still called the scalar line transform on every row.
`Inverse53Cas0Row` now lifts four output pairs per group: the low-pass samples
come from `data[0:sn]` and the high-pass samples from `data[sn:]`, and the lane
arithmetic wraps and shifts exactly like the scalar code. Rows with an odd
origin, rows under sixteen samples and the mirrored odd end keep the scalar
form.

Medians of three batches: HTJ2K lossless decode `1.04` to `0.98` and RPCL
`1.07` to `0.94`, so both are now ahead of HT engine; JPEG 2000 lossless decode
`1.16` to `1.14`, lossy `1.07` to `1.01`. The lossy HTJ2K path uses the 9/7
float transform, whose rows already had a kernel, so it is unchanged. Decoded
bytes and the frozen hashes are unchanged.

### Cleanup decoder limit (2026-12-07)

The block microbenchmark (`BenchmarkDecodeCleanup64`, one 64x64 block) puts
`decodeRemainingRows` at about 29% of a block decode and
`DecodeMagSgnGroups` at about 17%; the latter already runs eight quads per
vector group, roughly 45 cycles per group. Removing the scratch bounds checks
with fixed-length masks, inlining the reader's 32-bit fast path, carrying the
shared north neighbour between column pairs and unrolling the MagSgn
unstuffer's two-word path all measured neutral or up to 9% worse, so none was
kept. The row loop runs at about twelve cycles per column pair, which is two
dependent L1 table lookups plus the shifts between them: the VLC context
chain, not the instruction count, is the limit. A wider MagSgn kernel or
block-level parallelism is the remaining lever, not a shorter scalar loop.

One change was kept: with a single layer every code block contributes once, so
`gatherCBData` points at the packet body instead of copying each block out
(`b620e72` had already made the packet body a slice of the tile data). That
removes about 19 KB of block-sized copies per decode; JPEG 2000 decode moved
by five percent (lossless) and six (lossy) in
the same batches, with the HTJ2K rows unchanged inside the spread.

Change budgets: against the previous accepted report for the same case,
direction, corpus, and flags, a case may not regress by more than 20% (RLE,
JPEG, JPEG-LS) or 30% (JPEG 2000, HTJ2K). A budget catches a regression that
stays under a ceiling; it never relaxes one.

### 2026-12-14 — JPEG-LS mono decode reader-state hoist

The twelve-bit mono JPEG-LS decode row (`jpegls-near` on `mono12-detail`) was
the only JPEG-LS case above the old `1.30` ceiling at `1.33`. Two changes to
`decodeRowFast` in [`internal/jpegls/decode_fast.go`](../internal/jpegls/decode_fast.go)
closed it and the eight-bit row loop took the same treatment:

- The bit cache, the valid-bit count and the bit counter now live in loop
  locals for the whole row and are written back only around the calls that go
  through the reader (the run path, the escape read, a cold refill). The row
  loop touched those three reader fields six times per sample before.
- The unary terminator and the k-bit suffix are consumed with one cache shift
  instead of two.
- The context bias update is branchless: `b+n <= 0` and `b > 0` flip sign on
  noisy data, so the two candidates are selected with masks. The update is
  arithmetically identical to the reference's branch pair.
- One multiply serves both the bias accumulator and the reconstruction, since
  scaling by `2*NEAR+1` commutes with the sign flip.

Paired runs of the isolated decode (interleaved A/B, minimum of seven samples
per side to cancel host drift) put `mono12-detail`/`jpegls-near` at `1.319` →
`1.173`, and the lossless twelve-bit mono row at `1.169` → `1.002`. The matrix
bin for the near-lossless row reads `1.21` in the run tabulated below, which is
the same improvement seen through a noisier instrument. The colour
`ref-jls80`/`ref-jls81` decode rows moved to `1.216`/`1.213` and `rgb8-odd`
to `1.16`, so the family is inside `1.30` with three colour rows still above
`1.20`. Encode rows are untouched.

Every encode and decode byte is unchanged: three full batches report
`encoded_bytes_equal=true` on all 26 reference-compared encode rows and
`decoder_error=max=0 mse=0.000` on all 16 decode rows, and the 42 rows that
carry both digests agree byte for byte.

Measured 2026-12-14 with `-runs 9 -rounds 5`, three batches, medians of the
batch medians. Conditions: Intel Core Ultra 9 185H, `go1.27.4 windows/amd64`,
runner `259e3397…`, adapter `93fe0b06…`, `Dicom.Native.dll` `7af4fffb…`. No
absolute per-call time is recorded in this report or in the ones that follow
it: a time moves with the host and whatever else the host is running, and only
the ratio to the native reference on the same run is comparable. The dated
sections below this one predate that rule and quote their own local times as
step deltas; those times are historical, are not comparable with each other,
and the ratios they report are the numbers to read. Rows over a bound are the
open work:

| case | codec | op | ratio | verdict |
| --- | --- | --- | ---: | --- |
| mono14 f0 | j2k-lossless | encode | 1.385 | **over 1.30** |
| mono12-detail f0 | j2k-lossless | encode | 1.381 | **over 1.30** |
| mono12-detail f0 | j2k-lossy | encode | 1.343 | **over 1.30** |
| rgb8-odd f0 | j2k-lossy | encode | 1.333 | **over 1.30** |
| mono12-smooth f1 | htj2k-rpcl | encode | 1.328 | **over 1.30**, batch spread 16 percent |
| mono12-smooth f0 | htj2k-lossless | encode | 1.303 | **over 1.30**, batch spread 23 percent |
| rgb8-odd f0 | j2k-lossless | encode | 1.269 | over 1.20 |
| ref-jls81 f0 | jpegls-near | decode | 1.251 | over 1.20, batch spread 21 percent |
| mono12-smooth f0 | htj2k-rpcl | encode | 1.242 | over 1.20 |
| mono16-signed f0 | htj2k-lossless | encode | 1.225 | over 1.20, batch spread 38 percent |
| ref-jls80 f0 | jpegls-lossless | decode | 1.219 | over 1.20 |
| rgb8-odd f0 | jpegls-lossless | encode | 1.158 | over 1.10 but under 1.20 |

The remaining twenty-nine reference-compared cases sit below `1.20`, and
twenty-two of them below `1.10`: JPEG `0.24`-`1.14` across both directions,
JPEG-LS encode `1.16`, JPEG 2000 decode `1.05`-1.16, HTJ2K decode `0.95`-1.15.
This run is the quiet-window reference: five batches taken with total CPU near
five percent, gate green on all of them (130/130 encode rows identical, 80/80
decode rows `max=0`, 210/210 digests), and still a mean per-row spread of
seventeen percent between batches — the instrument's own noise, not the host's,
which is why a row within ten percent of a bound is marked with its spread.

Two movements are worth reading against the earlier table. The HTJ2K lossy
encode rows left the failure list when their quantization stopped rounding
through `float64`, and `ref-htj2k-lossy` decode fell from `1.604` at the start
of this work to `1.151` once the irreversible decoders stopped allocating and
zeroing a plane per tile per component. What is left over `1.30` is four
classic JPEG 2000 encode rows and two HTJ2K encode rows whose spreads overlap
the bound; every one of them is Tier-1 work, which the profile puts at 85 to 93
percent of the frame.

A single-case run says the two HTJ2K encode rows are not over the bound at all.
Filtering the harness down to one case with `-case` and repeating it seven
times gives `1.127` (median, `0.877`-`1.150`) for `htj2k-lossless` encode and
`1.118` (`1.033`-`1.280`) for `htj2k-rpcl`, against the `1.303` and `1.328` the
full matrix reports for the same rows. The difference is the process: a full
matrix run has already decoded and encoded twenty other cases before it reaches
these, and the heap that leaves behind changes the timing of a case that
allocates a quarter of a megabyte per encode. That is worth knowing when
reading any row's position, and it is why the two numbers are reported side by
side rather than one being chosen.

The four classic rows do not show that gap. Measured the same way they read
`1.321` (`mono14` lossless), `1.333` (`mono12-detail` lossless), `1.370`
(`mono12-detail` lossy) and `1.279` (`rgb8-odd` lossy) — consistent with the
matrix, so they are real. That puts three of them within two to six percent of
the bound and one already inside it. Specialising the refinement loop on the
distortion model, so a coefficient never tests it, measured neutral (the
branch predictor has long since learned it), and was reverted; the scan work
around the arithmetic coder is where the remaining few percent would have to
come from, and it is not reachable by rearranging source.

Two more attempts on those rows are worth recording because both looked bigger
than they were. Vectorising the per-column magnitude and refinement-bit
extraction does not survive arithmetic: a column averages two and a half
candidates, so a four-lane step costs as much in stores and reloads as the six
scalar instructions it replaces, and the arithmetic coder still has to consume
the results one at a time. And the per-block `clear` in `loadCoefficients`
looked like the decode-side win until it was measured properly: dropping both
clears took 31 percent off the lossless encode, but that build is not
equivalent — stale significance flags change how many candidates each pass
finds, so the saving was mostly the passes doing less work. Dropping only the
coefficient clear, which leaves the output identical because whole stripes are
overwritten, is worth one to three percent, and the flag clear cannot go at
all. Both reverted, tree untouched.

#### Where the work closed

The last measurements put the tier split at twenty-one rows under `1.10`, ten
between `1.10` and `1.20`, seven between `1.20` and `1.30`, and four over the
floor — the four classic JPEG 2000 encode rows already listed, at `1.32` to
`1.40`. Every decode row is inside `1.30`, and all but the JPEG-LS colour pair
are inside `1.20`. The gate for that run is green on all three batches (78/78
encode rows identical, 48/48 decode rows `max=0`, 126/126 digests).

Two decode-side attempts in the same period are recorded as measured negatives
so they are not retried: caching a column's flag word in a register instead of
reloading it per candidate in the significance pass came out worse at the
twenty-fifth percentile (+1.0) and the median (+3.4), and narrowing the
JPEG-LS colour decoder's line buffers from `int` to `int32` — halving the
traffic of the two row buffers that exceed L1 on a 960-wide image — was worse
at every statistic by up to 1.2 percent once the conversions were counted. The
line profile of that decoder explains why: its work is spread across twenty
lines at two to five percent each, with the context-field loads at 6.6 and the
Golomb `k` computation at 9.6, which is the same shape the Tier-1 passes have.

That is the honest end state of this pass: the decoders gained nineteen percent
from removing per-tile allocation and zeroing, the HTJ2K encoder gained twelve
from vectorising a rounding loop, and what remains over the floor is the
scalar Tier-1 work in the classic encoder, where every local edit measured
neutral, every semantic shortcut measured unsafe, and the reference's advantage
is instruction count rather than anything a rearrangement can reach.

#### Vectorised float rounding in the irreversible pipeline

`ConvertFloat32ToInt32` — the final step of an irreversible decode and of an
irreversible encode's forward transform — was a scalar loop calling
`math.RoundToEven` through `float64` per sample, and it took 14 percent of an
HTJ2K lossy decode on its own. `VCVTPS2DQ` rounds with the MXCSR mode, which is
round to nearest with ties to even, so the whole conversion is one multiply and
one instruction per eight samples.

`j2ksimd.RoundFloat32ToInt32` adds that kernel with a pure-Go fallback, and
[`internal/wavelet/dwt97.go`](../jpeg2000/internal/wavelet/dwt97.go) uses it for
both branches (the scaled one, whose float32 multiply matches the scalar
expression, and the scale-free one, whose hand-rolled `roundFloat32ToNearestEven`
is the same rule). `ConvertInt32ToFloat32` now goes through the existing
`ConvertInt32ToFloat32` vector kernel with a zero shift and unit scale instead
of a scalar loop.

Interleaved A/B on the isolated operations, median of seven samples per side:
HTJ2K lossy decode nineteen percent faster, classic lossy decode fifteen
percent, classic lossy encode twelve percent. In the matrix `ref-htj2k-lossy`
decode moved `1.650` → `1.476`; the
classic lossy decode row stays under `1.10`. Both the default and the
`-tags purego` builds pass the byte gate (78/78 encode rows identical, 48/48
decode rows `max=0`, 126/126 digests equal), and the rounded output is exactly
the scalar rounding, so no stream changed.

#### The HTJ2K encoder's quantization uses that kernel too

`quant.ApplyIrreversibleQuantization` was still running `math.RoundToEven`
through `float64` per coefficient — the same expression the kernel above
replaces, in the encoding direction, and about a tenth of an HTJ2K lossy
encode. Each subband row now goes through `j2ksimd.RoundFloat32ToInt32` with the
subband's own `deltaInv` as the scale, and the scalar loop finishes whatever the
kernel leaves (a row shorter than eight samples, all of it). Only the HTJ2K
encoder calls this function; the classic encoder quantizes on its own path, so
this moves the HTJ2K lossy rows and nothing else.

Eleven interleaved samples per side on the isolated HTJ2K lossy encode, one
sample per binary per round: 5.5 percent faster at the minimum, 10 at the
twenty-fifth percentile and 12.6 at the median. The byte gate is unchanged —
`VCVTPS2DQ` rounds to nearest with ties to even, which is what
`math.RoundToEven` does, and the two agree for every coefficient inside the
int32 range; the frozen encode hashes and `TestInterop` pass on both builds.

The same hunt in the classic encoder came up empty, which is why the rows still
over `1.30` are all classic. Its irreversible path does not call
`quant.ApplyIrreversibleQuantization` at all: `QuantizeFloatSubbands` covers
that ground in about one percent of a colour lossy encode, the forward colour
transform is below the profile's reporting floor, and `t1.SetQuantization` —
the scalar `math.Floor` loop that looked like the obvious target — is reachable
only from its own test. A colour lossy encode profiles as 85 percent Tier-1
work (MagRef 34, SigProp 34, Cleanup 14, with the arithmetic coder at 26),
which is the same wall the lossless rows stand at. Collapsing the two-shift
NMSE lookup into one measured within the noise floor at the minimum and was
reverted rather than kept for tidiness: the index expression is not where that
pass spends its time.

#### What the Tier-1 rewrite has to beat

Counting the work instead of guessing at it: one colour lossy encode of the
`rgb8-odd` frame runs 980,461 refinement candidates through MagRef, and a
MagRef pass divides into 42 percent arithmetic coder, 20 percent the NMSE table
lookup that feeds rate allocation, and 38 percent the column scan plus the
per-candidate bookkeeping that finds and classifies them. Suppressing the NMSE
accumulation on a probe build — output thrown away, measurement only — takes
9.4 percent off that encode at the minimum, which says the profile is telling
the truth about that fifth of the pass.

That sets the shape of the work. The coder share is already at the level an
isolated decision measures at, so a rewrite cannot buy much there. The NMSE
share is a table read and an add per candidate and cannot be re-derived from
the coefficients without reimplementing the significance rule the flags already
encode — a byte-identity risk this report will not take. The remaining target
is the scan and the bookkeeping: roughly a third of the pass, where the
operations are already minimal but entirely scalar, and where the reference's
compiler is doing the same arithmetic with fewer instructions per sample. Any
rewrite has to move that third, in increments, with the byte gate after each
one.

The NMSE idea was then tested rather than dismissed on argument, and it failed
on measurement. The refinement pass should, in principle, refine exactly the
samples whose magnitude reaches twice the pass bit-plane, which would let the
sum be computed from the coefficients in a vector pass. A probe that counted the
pass's own total and the derived total for every code block and bit-plane
matched 272 times and disagreed 53 times, always at one bit-plane per block and
always with the flags selecting more samples than the magnitude rule predicts.
The candidate set therefore depends on pass-order state the coefficients do not
carry, so recomputing the sum that way would change rate allocation on some
inputs while still passing the frozen fixtures — exactly the failure mode a
byte gate cannot catch. Reverted, and the twenty percent stays where it is.

That leaves the scan and bookkeeping as the only addressable share, roughly a
third of the pass and worth a few percent at best once vectorised, because the
per-column mask is five operations and the per-candidate work is seventeen. A
rewrite of this pass is worth attempting only for that few percent, and it will
not move a row from `1.35` to under `1.30` on its own.

#### The irreversible decoders were allocating and zeroing a plane per tile

Profiling the HTJ2K lossy decode instead of the encoder turned up something the
Tier-1 work had hidden: a tenth of that decode was the collector's
`memclrNoHeapPointers`, called by the large-object allocator for the two
conversion planes each component builds per tile. `ConvertInt32ToFloat32`
allocated a full float32 plane on every call, the HTJ2K ICT allocated three
more, and every one of them was zeroed by the allocator before being overwritten
whole.

Those planes now come from `planepool.AcquireFloatDirty` — the pool already
existed for exactly this, it just was not being fed — and each one goes back
once the round-to-integer step has consumed it, with the component's own
pointer cleared so nothing can read a returned buffer. The same treatment went
into the classic irreversible path.

Two measurements agree. On the isolated decode the interleaved minimum came
down 15 percent, and on the matrix's own `ref-htj2k-lossy` case — filtered out
of the harness with `-case` and run before and after, seven rounds per side —
the ratio moved from `1.489`–`1.674` to `1.252`–`1.509`. The three-batch gate
stays green (78/78 encode rows identical, 48/48 decode rows `max=0`, 126/126
digests). The row is still over `1.30` while the host is busy, but the same
case read `1.285` on a quiet host before this change, so the expected position
is under `1.20`.

The subband dequantizers were allocating the same plane a second time, on the
path that actually runs for a quantized codestream: `applyDequantizationBySubbandFloat`
and its HTJ2K twin each built their own float plane, so the pooling above only
covered the unquantized branch. They now take the caller's plane and convert
into it. With that, the cumulative interleaved A/B on the HTJ2K lossy decode —
against the untouched tree, eleven samples per side — comes out at 19 percent
at the minimum and twenty at the median, which is the whole decode-side gain in
one number rather than a chain of step deltas.

The matrix reflects it: `ref-htj2k-lossy` decode reads `1.252` under load in
the same three-batch run where the earlier tree read `1.441`, and the decode
column of the table is now empty of rows over `1.30`. What is left over the
floor is four classic JPEG 2000 encode rows, which is where the report turns
next.

#### The MQ encoder cannot be inlined further

Counting the decisions of one `mono12-detail` lossless encode gives 448,053 MQ
decisions, of which 68 percent miss `TryEncode` and take the out-of-line
`Encode` call; that path costs about three times what the MQ decoder spends per
decision. The obvious fix — one entry point whose fast path inlines
and whose renormalisation stays out of line — is not available: `Encode` reports
an inliner cost of 219 against the 80 budget even with the renormalisation loop
moved out, and a probe-plus-call wrapper still costs 126 because a call to a
non-inlinable function alone is charged 57. Both shapes were tried: the probe
and out-of-line call restructure, and a single `Encode` with `encodeSlow` and
`renormalise` split out. The first is what the tree already had, and the second
measured identical to within a tenth of a percent on the isolated encode, so it
was reverted
rather than kept. Closing the remaining MQ gap needs the decision inlined into
the pass loop by hand — one code path per pass, as the reference's macro does —
not another call shape.

The interval registers were the next suspect: `Encode` loads and stores `a`,
`c` and `ct` on every decision, and threading them through the pass loop as
parameters would keep them in registers between calls. Measured in isolation
over a stream of EBCOT-shaped decisions, the threaded variant is three percent
faster than the struct-resident one, because
store-to-load forwarding already hides the traffic. Not worth rewriting five
pass sites for, so the tree keeps the simpler shape. The same measurement also
puts a floor under the remaining MQ work: the arithmetic coder itself is about
four nanoseconds per decision, against the roughly seven the passes use,
including their scan and flag work.

#### Colour JPEG-LS encode bounds

The interleaved colour encode spends 78 percent of its time in one loop, and
inside that loop every component read and wrote its sample through
`pixels[pixelIdx+c]`, so each pixel cost six bounds checks. The pixel's
components are contiguous, so one reslice per pixel replaces them with one.
Interleaved A/B on the rgb8-odd fixture, nine samples per side: 1.1 to 1.3
percent faster at every statistic. Small, but the
only change in this pass that measured above the noise without touching the
coder's state machine.

The colour decoder has the same shape with more of them — each pixel reads four
neighbour triples, twelve bounds checks — so it was resliced the same way, and
the encoder's upper-row pair with it. Neither measured: a fifteen-sample A/B on
the decoder came out within a tenth of a percent at the minimum and slightly
worse at the tenth percentile, which is noise, and the encoder's upper-row pair
was the same. Both were reverted. The decoder's checks predate the loop's data
flow — the two line buffers are indexed by an offset the compiler cannot prove
in range, but the branch predictor has learned them and the address arithmetic
is already in flight — so eliminating them buys nothing measurable here. That
is worth recording because it is the opposite of the run-fill and
dequantization cases in this report, where the same class of change did pay.

#### Packet header allocation in the lossy encoder

Measured on that same configuration, the rate allocator is the encoder's
dominant cost and not the block coder: with the measuring callback removed it
encodes with 1.1 MB of allocation against 4.7 MB and forty-odd percent faster,
so roughly forty percent of the frame and eighty percent of its
allocation is spent deciding how much of each code block to keep. The callback
runs about 107 times per encode, and every probe re-encodes every packet
header.

The probe count comes from the search shape: the threshold is bisected over the
double range `[minSlope, maxSlope]` while pass slopes spread over orders of
magnitude, so nearly every halving crosses a slope and measures a new
selection. Bisecting the sorted candidate slopes instead — about seven probes —
was tried and reverted: it changed the lossy RGB codestream outright (`17418`
bytes against the committed `3074`), because the measured size is not monotone
in the threshold, which the reference's sticky "last allocation was fine" rule
exists to paper over. Getting this win back needs the same final allocation
from cheaper probes, not from fewer of them.

So the probes stayed and each one got cheaper. A measurement only needs the
total, so the packet encoder now has a measuring mode: the tag trees advance
exactly as they would, but the header bits, the inclusion records and the
packet bodies are rebuilt in scratch instead of allocated, and the byte total
is accumulated instead of materialized. The measured number is the same one the
real packets carry, which the frozen codestreams confirm — `packet.Header` and
`PacketLen` were already the only consumers of the discarded buffers.

Interleaved A/B on the matrix's lossy configuration, nine samples per side:
six to eight percent at the minimum and the median. In
the matrix this round did not resolve it either way — the untouched
`ref-htj2k-lossy` decode row moved `1.320` → `1.627` in the same run, so the
host was too busy for a five-percent effect to mean anything.

The inclusion slice inside the header encoder was still being allocated before
the measuring mode replaced it, so the first version of this change only
avoided the packet bodies. Fixed, the same probe drops another eight to eleven
percent, and allocation per lossy encode
falls from 4.7 MB and 18848 objects to 2.2 MB and 10973.

**Those figures are for the codec's default parameters, not for the matrix
row.** The matrix builds its lossy encoder with
`NewLossyParameters().WithRateLevels([]int{16})`, and
`AllocateLayersThresholdMeasured` takes the `budget >= fullRate` shortcut for
that configuration: it selects the threshold once and never runs the ~107
probes. Measured with the matrix's exact parameters the encode makes 1376 allocations against 10973 with the codec defaults — the same codec,
two different paths, the matrix's path almost forty percent cheaper. So the
measuring mode and the pooled
snapshot are real gains for the default path and change nothing in the matrix
rows this report is tracking; the matrix's lossy encode profile is 73 percent
Tier-1 (MagRef 22.6, Cleanup 13.0, SigProp 11.7 flat) and 18 percent MQ, which
is the same wall the lossless rows hit.

Two follow-ups on that wall came back negative and are recorded so they are not
retried. First, garbage collection is not what makes a decode row swing between
`1.10` and `1.55`: the lossless decoder allocates 135 KB and 674 objects per
frame, but running its benchmark with `GOGC=off` lands inside the same spread as
the default setting, so collector work is
under a percent of that path and pre-sizing the decoder's buffers would buy
nothing. Second, the MagRef pass builds a four-element slice over a column's
stripes and indexes it by row; replacing that with direct indexing removes the
slice header and the index is provably in range, yet eleven interleaved samples
put the minimum two and a half percent worse — on a change that
should have been free — so it was reverted instead of being kept on the
assumption that less source means less time. Both results say what the profile
does: the Tier-1 passes are close to what the Go compiler produces from this
shape, and the distance that remains to the reference is spread across the
per-sample work rather than sitting anywhere a local edit can reach.

The last two structural ideas were ruled out by measurement before any code was
written. Hand-inlining the arithmetic coder into the three passes was the
largest one left, and its case rests on the call: a `//go:noinline` probe with
the decision's argument shape costs `0.844` and `1.015` ns, so the 305k calls a
lossy encode makes are worth a couple of percent at most. Replacing the
probe-then-encode pattern with a single call would be worse than that — over
one decision stream, calling `Encode` for every bit is nine percent slower than
probing first, so the inline `TryEncode` earns that
percent because most decisions never reach the out-of-line body. The two-call
shape the passes already use is the better arrangement, and inlining would have
to pay for itself out of the minority that does reach it. Vectorising the pass
scans is smaller still: the per-column candidate mask is one load and four ALU
operations, and everything it guards — the serial coder and the flag updates —
stays scalar.

#### The matrix cannot resolve ten percent on a busy host

Two back-to-back runs of the same binary, no code change and no rebuild between
them, differ by a median of 11.6 percent and by up to 68.8 percent across the 42
reference-compared rows: `mono12-smooth` HTJ2K-lossy encode read `1.023` in the
first and `1.727` in the second, `ref-jpeg-extended-12bit` decode `1.049` then
`0.757`. The bias is one-sided while the machine is loaded, because the ratio
compares a Go encoder whose collectors and goroutines compete for the CPU with
a single-threaded native one that does not, so contention inflates the ratio
instead of scattering it evenly.

The consequence for this report is that a matrix row is only evidence at the
quiet-host noise floor — the early-morning runs in the sections above moved a
few percent between batches — and while the host is busy, an isolated
interleaved A/B of one operation is the only instrument that resolves a
ten-percent change. Every figure quoted for a change in this document was
measured that way; the matrix tables are the slow-moving snapshot, not the
per-change evidence.

The aggregation was ruled out as the cause. The harness alternates which side
starts each round and reports the ratio of the two median series. Dumping the
per-round samples and recomputing the same back-to-back runs with a per-round
paired ratio instead — the statistic a load-drift argument would prefer —
gives an A/A spread of 9.9 percent at the median and 33.9 at the ninetieth
percentile, against 12.0 and 31.5 for the ratio of medians, and 12.2 and 37.0
for the paired minimum. Pairing neither narrows nor widens the spread
materially, so the harness reports the statistic it should and a busy host
simply cannot decide a five-percent question. Running the baseline in a quiet
window is the fix; changing the aggregation is not.

A quiet window (total CPU six percent) brings the mean batch-to-batch spread
down to eight percent, but it does not make the rows comparable across hours: a
single batch still reports `ref-j2k90` lossless decode anywhere between `1.103`
and `1.551` for the same code, and the morning's readings for the encode rows
come out below the afternoon's with the same binaries. Whatever moves those
numbers is inside the run — a collector cycle or a scheduler decision landing
in one of the nine samples — not something an idle CPU removes. The isolated
interleaved A/B, which compares two binaries a few milliseconds apart on the
same data, remains the only instrument that resolves the changes this document
records.

#### Reusing the probe snapshot

Each rate-allocation probe has to remember and restore every code block's layer
assignment, because encoding the headers mutates them. That snapshot was copied
into fresh slices for every block on every probe, and the restore handed the
old slices back, so the next probe grew them again: with one layer, the
per-block `LayerPasses` slice was allocated afresh about a hundred times per
encode. A `layerMeasurer` now owns the snapshot buffers and reuses them across
probes, the restore writes the saved values back into the block's existing
slice instead of replacing it, and `applyCandidateLayerAssignments` only grows
when the capacity is short. Both encoders build the measurer once per
allocation instead of once per probe.

Allocation per lossy encode falls from 2.2 MB and 10973 objects to 1.3 MB and
5566. Interleaved A/B, nine samples per side: three percent faster at the
minimum and five and a half at the median. Together with the measuring mode from
the section above, the same operation came down by about a quarter in the
configuration this pass measured.

The matrix's lossy profile is `rate=16; layers=1`, and in that configuration
the profile does not look like the lossless rows: about a quarter of the frame
is runtime (`lock2`, `unlock2`, `preemptM`, `memclr`, `scanObject`), and
allocation is 4.7 MB per encode against 195 KB for a lossless encode. Two of
the allocation sites are pure bookkeeping:

- `buildPassLengths` built a fresh `[]int` per code block on every packet
  header. It now writes into a scratch slice the packet encoder reuses, which
  the length coder only reads before the next code block is written.
- `pe.packets` was appended to without a capacity, and the rate allocator walks
  the packetisation once per measured layer, so the slice regrew repeatedly.
  `packetCount` now sizes it once from the precinct grid.

Interleaved A/B on the matrix's own configuration (`NewCodecWithRate(16)`,
256×256 sixteen-bit mono), seven samples per side: the pass-length scratch
alone took eighteen percent off the minimum, and both changes together sixteen.
The matrix rows themselves do not
show it — `j2k-lossy` encode stayed at `1.39`-`1.40`, and the suite's own drift
in that run, where the untouched `ref-htj2k-lossy` decode moved `1.273` →
`1.320`, is larger than the isolated gain. The changes are kept because they
cut allocations by a third and stay byte-identical, but they are not what will
move those rows.

#### Row-wise dequantization in both irreversible decoders

The subband dequantization of a lossy decode scaled one sample at a time
behind a per-sample `idx < len(data)` guard, and the classic decoder also
converted its step size to `float32` inside that loop. It measured eight
percent of an HTJ2K lossy decode. Both decoders now reslice the row once and
walk it; a row that runs past the plane keeps the guarded path, so the
clipping behaviour is unchanged and every other row costs one multiply per
sample.

Interleaved A/B on the isolated HTJ2K lossy decode, minimum of nine samples per
side: 8.6 percent faster. In the matrix
`ref-htj2k-lossy` decode moved `1.476` → `1.273` — the row that had been the
worst in the suite is inside the `1.30` floor — and `ref-j2k91` decode
`1.076` → `1.007`. The classic lossy decode measured a smaller move (about one
percent at the minimum, four at the median), within its noise.

Two properties of these numbers matter when reading them. They are ratios from
one batch, and the host was carrying other work: a re-measurement two hours
later moved `htj2k-lossy` encode from `1.256`-`1.292` to `1.322`-`1.334`
without a code change, and `ref-jpeg422` decode from `1.155` to `1.199`. A row
within ten percent of a bound is therefore undecided until it is re-measured,
which is why the report keeps the verdict buckets coarse. The byte gate, in
contrast, is exact and was run on this same build: 78/78 encode rows identical,
48/48 decode rows `max=0`, 126/126 digests equal, no case reported an error.

### Recording and judging a comparison run

Record procedures here, not results: a ratio depends on the host, the reference
build, and the corpus revision, so a number copied from another machine says
nothing. Produce the numbers with the harness and keep them in a dated report.

Absolute per-call times are not recorded at all, and should not be added. They
are a property of the machine and its current load rather than of the codec,
and a defensible measurement needs an idle host that nobody can guarantee
later. The ratio to the native reference, taken in the same batch on the same
host, is what the bar is stated in, and it survives a slow or busy machine as
long as both sides slow together. A report therefore carries the verdict and
the ratio, plus the host, Go version, runner and adapter hashes that make the
measurement reproducible; the raw CSV stays outside the repository.

**A speed change is gated on byte identity before it is measured.** Run
`go test -run TestInterop ./benchmarks` after every change to a codec path and
before doing anything else with it: the test re-encodes every frozen fixture,
decodes every reference stream and fails on a single byte of drift, which is
the same evidence the comparison rows record. A change that has not passed that
gate is not timed, and a change that shows no measured gain is reverted instead
of kept, so the tree only carries work that is both byte-exact and faster.
Before a change is recorded in a report, run the three-batch matrix and confirm
`encoded_bytes_equal=true` on every reference-compared encode row and
`decoder_error=max=0 mse=0.000` on every decode row.

1. Build the runner and adapter with the flags above and record the SHA-256 of
   `dicom-native-bench.exe` and `Dicom.Native.dll` with the run.
2. Run three batches with `-runs 9 -rounds 5 -reference`, keeping the corpus,
   stream directory, and build settings fixed, and take the median of each
   row's samples across the batches.
3. Compare rows only with the same codec, operation, settings, and
   `input_sha256`. Do not compare absolute times or ratios across machines.
4. Re-measure a row whose median sits within ten percent of a bound, or whose
   batch-to-batch spread exceeds ten percent, with a larger `-runs` and more
   rounds on the same host. Keep the re-measured value, and note the host
   behaviour next to it.
5. Judge a row against `1.20` first and `1.30` second. A miss is recorded as a
   miss; an outlier batch is not a substitute for a re-measurement, and a row
   that passes only because its reference side was also slowed down is still a
   pass, since the bar is a ratio.

## Regenerate benchmark fixtures

[selection.json](../benchmarks/selection.json) records source files, selected
frames, crops, and the five streams generated by the local C/C++ adapter.
Use `extract` from the repository root when refreshing the corpus. Supply the
directories that contain the named source files and choose a new destination.
The paths below are examples for this corpus.

```powershell
$rebuilt = '.cache/benchmarks/rebuilt'
& $bench extract -out $rebuilt -reference $reference `
  -root 'radicom=D:/Code/rust/radicom/tests-data' `
  -root 'fo-dicom=D:/Code/dotnet-source/fo-dicom/Tests/FO-DICOM.Tests/Test Data' `
  -root 'fo-codecs=D:/Code/dotnet-source/fo-dicom.Codecs/Tests/Acceptance' `
  -root 'extension=D:/dicom-test2'
& $bench verify -fixtures $rebuilt
```

The Go extractor writes reduced DICOM datasets and a manifest of per-frame
SHA-256 hashes. It preserves palette indices, LUTs, and encapsulated inputs.
`verify` checks transfer syntax, frame layout and frame hashes against the
embedded corpus. The original datasets are required only for regeneration.

## Fixture locations

| Location | Purpose |
| --- | --- |
| [benchmarks/fixtures/](../benchmarks/fixtures) | Embedded performance inputs for the Go and C/C++ runner. |
| `.cache/benchmarks/` | Local binaries, reports, and frozen decode streams. |

For a new performance fixture, compare the frame identity using metadata
and pixel SHA-256, then retain a new case when it covers a distinct codec
workload. Record the source and select a representative frame or crop.
