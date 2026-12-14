# DICOM Codec Performance and Validation

The codec test matrix is byte-gated first and timed second: every encoder row must
reproduce the C/C++ reference stream, and every decoder row must reproduce its
pixels, before its ratio to the native call means anything. This document records
the procedures and the current snapshot; per-change evidence lives in the Git
history and in dated reports.

## Run the benchmark

Build from the Go repository root. The executable embeds the 23 DICOM files from
[benchmarks/fixtures](../benchmarks/fixtures) and runs from any working directory.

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
`-codec` accepts a family (`rle`, `jpeg`, `jpegls`, `jpeg2000`, `htj2k`) or an
individual profile listed in the [matrix](../benchmarks/main.go); `-case` accepts
a DICOM filename stem. The default matrix has 47 frame operations across 12
profiles: grayscale, RGB, palette, odd dimensions, signed samples, 8- to 16-bit
precision, both selected frames of `mono12-smooth`, JPEG-LS RGB encode rows, and
line-interleaved JPEG-LS reference streams.

Each operation gets one warm-up and `-runs` timed samples. Every sample is a
single codec call, timed the way the C/C++ adapter times its own calls, and the
storage a decoder grows is carried into the next call so allocation is not
measured as codec work. The CSV records nanoseconds per call, the median, the
sample times, and SHA-256 for the input and output. File I/O, DICOM parsing,
per-call input copies and output setup, hashing, and correctness checks happen
outside the timers. Go calls the codec's frame API directly.

### Extract a fixture's pixel data

The fixtures are reduced DICOM datasets, not raw frames: each holds the pixel
module and the selected full frames. `frames` writes the payload the matrix feeds
to a codec, through the same loader the benchmark uses
([`benchmarks/frame.go`](../benchmarks/frame.go)), so its SHA-256 equals the
`input_sha256` column of the CSV and the `frame_sha256` entries of the extraction
manifest:

```powershell
& $bench frames -case mono12-smooth -out .cache/benchmarks/frames
mono12-smooth f0 288x288x1 stored=12 allocated=16 signed=false photo=MONOCHROME2 compressed=false bytes=165888 sha256=0689de05…
```

`-frame` selects one fixture frame index; without it every frame is written to
`<case>-f<index>.bin`. The payload keeps the benchmark's conventions: packed
little-endian samples in the frame's storage layout, palette cases keep their
indices instead of rendering through the LUT, and an encapsulated fixture
(`ref-*`) yields the compressed codestream itself. The index is the fixture's
own, which is the `frame` column of the CSV, not the DICOM frame number recorded
in `selection.json`. [`examples/extract_pixels`](../examples/extract_pixels) is a
generic demo for arbitrary files.

## Compare with native codecs

The comparison uses the [C/C++ adapter](../benchmarks/reference/native.cpp),
adapted from
[radicom-codecs](https://github.com/cocosip/radicom-codecs/tree/8e31a5ed62b9f0cc1b154cc0d45ec6771c557b66/benchmarks/reference).
The Go runner starts it once and sends preloaded frames over its binary protocol;
neither side runs .NET. The adapter reaches the JPEG, JPEG-LS and HT codecs
through `Dicom.Native.lib` and loads `Dicom.Native.dll` at run time.

### Build the reference native library

Use the patched tree described in
[reference-codec-adjustments.md](reference-codec-adjustments.md). The unpatched
library exports only `InvokeHTJ2KEncode`/`InvokeHTJ2KDecode`, so the adapter fails
to link on the two `*Frame` symbols.

```powershell
$foCodecs = '<fo-dicom.Codecs checkout>'
git -C $foCodecs switch --detach d026cecda31d5c0946e40e3ae4a4919a06260a66
git -C $foCodecs apply .\htj2k-reference.patch   # Appendix A, saved to a file
$project = Join-Path $foCodecs 'Native/Windows64/build_x64/Dicom.Native.vcxproj'
msbuild $project /t:Rebuild /p:Configuration=Release /p:Platform=x64 `
  /p:PlatformToolset=v143 /p:VCToolsVersion=14.44.35207
$nativeDll = Join-Path $foCodecs 'Native/Windows64/build_x64/bin/x64/Release/Dicom.Native/Dicom.Native.dll'
```

Keep `Dicom.Native.lib` beside that DLL. The project targets `v143` and the
installed Windows SDK; override the toolset only where that one is missing.
Confirm the exports before recording a baseline:

```powershell
dumpbin /exports $nativeDll | Select-String 'InvokeHTJ2K.*Frame'
```

### Build the adapter

```powershell
& ./benchmarks/reference/build.ps1 -FoCodecs $foCodecs -NativeDll $nativeDll
$reference = '.cache/benchmarks/native/dicom-native-bench.exe'
Get-FileHash $reference, '.cache/benchmarks/native/Dicom.Native.dll'
& $bench -streams $streams -reference $reference `
  > .cache/benchmarks/compare.csv 2> .cache/benchmarks/compare.log
```

The comparison decodes each encoder's output with both decoders, outside the
timed calls. Lossless outputs must reproduce the source pixel bytes. JPEG-LS
near-lossless checks a maximum sample error of NEAR=3. For lossy JPEG, JPEG 2000,
and HTJ2K the report records maximum sample error and mean squared error. Encoded
hashes include headers, comments, and padding as returned by each codec. For the
two JPEG 2000 families the runner reads the `COM` text of the reference stream and
configures this module's encoder with the same text before timing, because `COM`
is a parameter, so the byte comparison covers the coded stream instead of each
encoder's identity. If a reference stream carries no usable registration prefix,
the CSV adds `encoded_bytes_equal_without_com`, which compares the streams with
the main-header `COM` segments dropped. The adapter has no RLE implementation, so
RLE rows have empty native timing columns. An operation or correctness failure is
reported in the CSV and produces a nonzero exit code after the selected cases run.

JPEG-LS byte equality needs the interleave settings below: the adapter encodes
color sample-interleaved (`ILV 2`) and the Go encoder does the same. The
line-interleaved (`ILV 1`) fixtures `ref-jls80` and `ref-jls81` exercise
decoder-only support. `-case ybr422` runs the packed YBR_FULL_422 encode check
without `-reference`, because the adapter only accepts RGB color input for
encoding.

### Effective reference settings

The adapter receives the syntax as the last arc of the transfer syntax UID and
maps it to one codec call. Compare a timing only against a profile whose settings
agree with it:

| id | profile | reference call | effective settings |
| --- | --- | --- | --- |
| 50 | `jpeg-baseline` | JPEG reference | lossy, quality 90, 4:2:2 color or gray |
| 51 | `jpeg-extended` | JPEG reference | lossy, quality 90, 4:2:2 color, 12-bit samples |
| 57 | `jpeg-lossless` | JPEG reference | lossless, predictor 2, point transform 0 |
| 70 | `jpeg-sv1` | JPEG reference | lossless, predictor 1, point transform 0 |
| 80 | `jpegls-lossless` | JPEG-LS reference | NEAR 0, `ILV 0` gray and `ILV 2` color |
| 81 | `jpegls-near` | JPEG-LS reference | NEAR 3, same interleave |
| 90 | `j2k-lossless` | reference | one layer, rate 0, reversible 5/3, MCT on RGB |
| 91 | `j2k-lossy` | reference | one layer, rate 16 scaled to coded precision, irreversible 9/7, MCT on RGB |
| 201 | `htj2k-lossless` | HT engine bridge | reversible, progression `RPCL` (engine default) |
| 202 | `htj2k-rpcl` | HT engine bridge | reversible, progression `RPCL`, requested |
| 203 | `htj2k-lossy` | HT engine bridge | irreversible, progression `RPCL` (engine default) |

The adapter rejects a layout it does not model: `HighBit+1` must equal
`BitsStored`, storage must be interleaved and 1 or 2 bytes, and a frame carries 1
or 3 samples. The adapter scales `j2k-lossy`'s rate by the coded precision because
this module multiplies `Rate` by `BitsStored/BitsAllocated`; without the scale a
12-bit-in-16-bit frame would compare a 12:1 budget against a 16:1 one.

### Interoperability status

The full 47-row matrix reports no failing case. Every lossless row decodes to
identical samples in both directions (`max=0 mse=0.000`), and every
reference-compared encoder row reproduces the reference bytes exactly
(`encoded_bytes_equal=true`), gray and colour alike, including the lossy JPEG 2000
and HTJ2K rows once the `COM` comment is aligned; the current run measured 26 of
26 encode rows identical and 16 of 16 decode rows pixel-identical.

JPEG 2000 lossless also reproduces the complete reference codestream on
`mono12-detail`, `mono14` and `rgb8-odd`, apart from the main-header `COM` text;
`TestInteropLosslessCodestreamMatchesReference` in `benchmarks/` checks both
properties, so tile data, pass allocation, packet headers, `Psot` accounting and
the MQ flush cannot drift silently. The reference comment is not copied into the
library default: it names the encoder that produced the stream. Set
`DICOM_NATIVE_BENCH` when the adapter is not in the default
`.cache/benchmarks/native` location; the test skips when the binary is absent.

## Performance acceptance baseline

Correctness gates a case first. Timings then pass or fail on a three-step ladder
that is the same for every family and both directions:

- **`1.10` is the target.** A case at or below it is done.
- **`1.20` is acceptable** only where `1.10` does not prove reachable for that
  case, and the report says which rows those are.
- **`1.30` is the floor.** No case may exceed it, and no family-level exemption
  softens it: a case above `1.30` blocks a release.

RLE has no native comparator and carries only the correctness gate. The interim
`1.40`/`2.40`-style ceilings this document once carried were regression bounds
from the 2026-12-04 baseline, not acceptable results, and are withdrawn.

### Measurement rules

A ratio depends on the host, the reference build, and the corpus revision, so
compare only rows produced in the same batch with the same flags. Absolute
per-call times are not recorded: they are a property of the machine and its load.

```powershell
& $bench -codec jpeg2000 -runs 9 -rounds 5 -streams $streams -reference $reference
```

`-rounds` repeats each case and alternates which implementation starts, so
first-run warmth cannot favour either side; take the median over every round's
samples. A busy host drifts by up to 10% between back-to-back batches, which is
larger than most remaining gaps; a row is only evidence at the quiet-host noise
floor. While the host is loaded, an isolated interleaved A/B of one operation is
the only instrument that resolves a ten-percent change, and the matrix tables are
the slow-moving snapshot, not the per-change evidence.

**A speed change is gated on byte identity before it is measured.** Run
`go test -run TestInterop ./benchmarks` after every change to a codec path: it
re-encodes every frozen fixture, decodes every reference stream, and fails on a
single byte of drift. A change that has not passed that gate is not timed, and a
change that shows no measured gain is reverted instead of kept.

1. Build the runner and adapter with the flags above and record the SHA-256 of
   `dicom-native-bench.exe` and `Dicom.Native.dll` with the run.
2. Run three batches with `-runs 9 -rounds 5 -reference`, keeping the corpus,
   stream directory, and build settings fixed; take the median across batches.
3. Compare rows only with the same codec, operation, settings, and
   `input_sha256`.
4. Re-measure a row whose median sits within ten percent of a bound, or whose
   batch-to-batch spread exceeds ten percent, with a larger `-runs` and more
   rounds on the same host.
5. Judge a row against `1.20` first and `1.30` second. A miss is recorded as a
   miss; an outlier batch is not a substitute for a re-measurement.

### Current status

Three batches, `-runs 9 -rounds 5 -reference`, medians across the batches. **No
row's median exceeds `1.30`**; the thirteen rows still above `1.20` are:

| case | codec | direction | median |
| --- | --- | --- | ---: |
| mono16-signed | htj2k-lossless | encode | 1.28 |
| ref-htj2k-lossy | htj2k-lossy | decode | 1.28 |
| rgb8-odd | j2k-lossy | encode | 1.27 |
| mono12-smooth | htj2k-lossless | encode | 1.27 |
| mono12-detail | j2k-lossy | encode | 1.25 |
| mono12-smooth | htj2k-rpcl | encode | 1.25 |
| mono14 | j2k-lossless | encode | 1.24 |
| mono12-smooth | htj2k-lossless | encode | 1.24 |
| mono12-detail | j2k-lossless | encode | 1.22 |
| rgb8-odd | jpegls-lossless | decode | 1.22 |
| rgb8-odd | jpegls-near | decode | 1.21 |
| ref-jls80 | jpegls-lossless | decode | 1.21 |
| ref-jls81 | jpegls-near | decode | 1.21 |

Every other row is at or below `1.20`. The worst remaining gap is JPEG 2000
lossy encode (`1.25`-`1.27`); its cost is about 85% classic Tier-1 scan and MQ,
plus the measured-threshold rate allocation. The source-level levers there are
exhausted; the next step is a Tier-1 pass kernel in assembly, gated on the byte
test above.

A later verification run of the same tree, during a busier period, moved two rows
above `1.30` (`ref-htj2k-lossy` decode `1.36`, `rgb8-odd` JPEG 2000 lossy encode
`1.32`) without a code change; that is the host drift described above, not a
regression. Re-measure in a quiet window before judging those two rows.

## Performance history

Accepted changes, newest first. Failed or neutral experiments are not kept in the
tree; their measurements remain in the Git history.

- **2026-12-14 — classic JPEG 2000 Tier-1 MQ inlining.** Inline the MQ decision
  and sign coding in the significance, magnitude-refinement and cleanup passes,
  keeping `A`, `C`, `CT` in locals and writing them back only at pass boundaries.
  The five former over-floor encode rows moved to `1.20`-`1.27` (mono14 `1.34` to
  `1.24`, mono12-detail lossless `1.32` to `1.22`, mono12-detail lossy `1.35` to
  `1.25`), with the codestream byte-identical.
- **2026-12-14 — JPEG-LS mono decode reader-state hoist.** Keep the reader state
  in locals across a scan line instead of reloading it per block.
- **2026-12-14 — irreversible decoder and quantizer work.** Vectorised float
  rounding, row-wise dequantization in both irreversible decoders, a shared HTJ2K
  quantization kernel, and no per-tile plane allocation and zeroing.
- **2026-12-14 — lossy packet header allocation.** Reuse the probe snapshot and
  avoid rebuilding packet headers for every rate-allocation probe.
- **2026-12-14 — colour JPEG-LS encode bounds.** Clamp the colour encode bound
  once per row instead of per sample.
- **2026-12-07 — JPEG parity and HTJ2K decode.** Annex K tables, `jccolor.c`
  fixed-point coefficients, `islow` inverse transform and `h2v1_fancy_upsample`
  for JPEG; deleted the per-code-block table build that made HTJ2K decode 52x;
  AVX-256 return paths, 5/3 inverse row kernel, cleanup decoder limit, and HTJ2K
  decoder buffer reuse.
- **2026-12-04 — baseline.** The quantised wall clock overstated this module's
  cost; its interim ceilings are withdrawn.

## Regenerate benchmark fixtures

[selection.json](../benchmarks/selection.json) records source files, selected
frames, crops, and the five streams generated by the local C/C++ adapter. Use
`extract` from the repository root when refreshing the corpus. Supply the
directories that contain the named source files and choose a new destination; the
paths below are examples for this corpus.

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

For a new performance fixture, compare the frame identity using metadata and
pixel SHA-256, then retain a new case when it covers a distinct codec workload.
Record the source and select a representative frame or crop.
