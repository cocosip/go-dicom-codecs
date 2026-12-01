# DICOM Codec Performance and Validation

## Scope and Order

Compare the pure-Go codecs in this module with the codecs shipped by
[fo-dicom.Codecs](https://github.com/fo-dicom/fo-dicom.Codecs). Work through the
families in this order. Do not start the next family until every transfer
syntax in the current family passes the performance gate and the correctness
checks.

| Order | Family | Transfer syntaxes | Reference implementation |
| --- | --- | --- | --- |
| 1 | RLE | RLE Lossless | Managed C# codec in `Codec/DicomRleCodec.cs` |
| 2 | JPEG | Process 1, Process 2/4, Process 14, Process 14 SV1 | libjpeg-turbo via `Dicom.Native` |
| 3 | JPEG-LS | Lossless, Near-Lossless | CharLS via `Dicom.Native` |
| 4 | JPEG 2000 | Lossless, Lossy | OpenJPEG via `Dicom.Native` |

HTJ2K is outside this pass. If it is added later, give it the same gate and
record its reference codestream size separately because the native reader can
emit padding.

## Constraints

- The codec packages (`codec/`, `rle/`, `jpeg/`, `jpegls/`, `jpeg2000/`) must
  remain pure Go. Do not add cgo, `import "C"`, or a new module dependency for
  a codec or for a benchmark path.
- `CGO_ENABLED=0 go build ./...` must succeed after every codec change.
- Existing dependencies may be used, but a new dependency is not a substitute
  for a small, correct implementation. Do not vendor a native library.
- The reference harness under `.cache/benchcmp/` is developer-only tooling and
  is not committed. It may call .NET and Python, but nothing under `rle/`,
  `jpeg/`, `jpegls/`, or `jpeg2000/` may import it.
- The reference native library is a locally patched fo-dicom.Codecs build. The
  exact changes, the base commit, the patch, and how to apply it are in
  [reference-codec-adjustments.md](reference-codec-adjustments.md). Record the
  native build and patch digest together with every baseline.

## Shared Input and Timing Rules

- Extract Pixel Data once from the project corpus and the additional
  `dicom-test2` corpus. Save one raw buffer per frame, including every frame
  in multi-frame files. Keep frames with different content even when their
  dimensions match. Decode an already compressed source once and record its
  source transfer syntax.
- Record the sample ID, corpus-relative name, frame index, Rows, Columns,
  Samples per Pixel, Bits Allocated, Bits Stored, High Bit, Pixel
  Representation, Photometric Interpretation, Planar Configuration, byte
  order, pixel byte count, and SHA-256.
- Apply byte-order conversion, plane reordering, and unused-bit handling once
  during extraction. Preserve sample values, signedness, and color
  interpretation. Check the input length, SHA-256, and metadata before each
  implementation runs.
- The corpus is generated locally and stays under the ignored `.cache/`
  tree: 21 derived fixtures plus every frame of the 18-file
  `D:\dicom-test2` corpus (78 frames, about 264 MiB raw). The extractor
  decodes encapsulated sources once with pydicom and imagecodecs, and
  `.cache/benchcmp/checkextract` cross-checks each extracted frame against
  the Go decoders.
- List each frame, transfer syntax, and parameter set as a separate case.
  Cover small and large frames, 8/12/16-bit data, grayscale and color,
  signedness, and multi-frame data. Record the effective options, including
  quality, subsampling, Huffman strategy, predictor, point transform, restart
  interval, NEAR, decomposition levels, code blocks, layers, and progression
  order.
- Build both implementations in Release mode on the same machine. Record the
  architecture, Go and .NET versions, native-library revision, and active
  SIMD paths. Pin both processes to the same logical CPU when the platform
  allows it.
- Time one implementation per process. Finish the whole family for one
  implementation and wait for the process to exit before starting the other.
  Keep the case order, warm-up, and batch policy equal on both sides. Record
  process start and end times.
- Time operations on preloaded buffers. DICOM parsing, disk I/O, process
  startup, hashing, and comparisons happen outside the timed interval. For
  decode, both sides receive the identical frozen codestream.
- Warm up three operations per case and direction. Run five timed rounds.
  Each round starts at one operation and doubles the batch until the round
  lasts at least 5 ms, and it always runs at least eight operations so one
  slow sample cannot decide the round. Normalize by the actual operation
  count. Take the minimum round time for each implementation; that removes
  scheduler, GC, and timer granularity noise while preserving the codec cost.
  Save every round, not only the minimum.
- Force a collection before each case so one case does not inherit the heap
  fragmentation left by the previous one. Keep that call outside the timed
  interval.
- Run the whole family at least three times on each side and keep the fastest
  sample per case. A shared developer machine drifts by tens of percent
  between runs; the minimum over repeated runs is the only figure that
  compares two implementations fairly.
- Record the total elapsed time per file and direction. Do not use MB/s as
  the acceptance statistic.

## Standard Validation Workflow

1. **Benchmark encoding.** Time Go and the reference on the same raw Pixel
   Data and effective settings. Compare the minimum round time per operation
   across the five rounds. Keep the same batch policy and warm-up on both
   sides.
2. **Check the encoded payload.** Outside the timer, compare the complete
   encoded frame payloads: length, SHA-256, frame boundaries, fragment
   headers, and container padding. For RLE, byte equality with the fo-dicom
   managed encoder is expected and currently observed. For the native JPEG,
   JPEG-LS, and JPEG 2000 encoders, byte equality is not a correctness
   requirement; a different but valid codestream is acceptable if the
   cross-decode checks below pass. Record whether the payloads match.
   Before a byte comparison, align or strip `COM` comment segments; a comment
   difference is encoder metadata, not image data. The expected texts and the
   current matches are listed in
   [reference-codec-adjustments.md](reference-codec-adjustments.md#6-com-comment-marker-alignment).
3. **Cross-decode both codestreams.** Feed each encoder output to both
   decoders. Require matching output dimensions, length, bit depth,
   signedness, color interpretation, and planar layout. For lossless
   syntaxes, require byte-identical Pixel Data and equality with the source.
   For lossy syntaxes, record the reconstruction error under the agreed
   settings. Save both codestreams when a cross-decode fails.
4. **Benchmark decoding.** Both implementations decode the same reference
   codestream. Time the decoder on preloaded bytes and compare the minimum
   round time.
5. **Apply the performance gate.** For each case and direction, compute

   ```
   ratio = Go minimum time / reference minimum time
   ```

   A ratio below `1.00` means Go is faster. The gate applies per frame,
   syntax, configuration, and direction; do not pass a family on an average.

   The gate is `1.00` for RLE, where the Go codec must match or beat the
   managed reference, and `1.10` for JPEG Process 1 (baseline, 8-bit), where
   the Go codec is expected to match libjpeg-turbo. It is `1.25` for JPEG
   Process 2/4 (extended, 12-bit), Process 14, and Process 14 SV1, and for the
   JPEG-LS and JPEG 2000 families. Those paths decode a serial bitstream
   where the reference relies on hand-tuned SIMD IDCT and entropy kernels
   that pure Go cannot reach without dedicated per-format assembly, so a
   slightly wider band is accepted there. Any case above its band blocks the
   family until it is fixed or the recorded baseline explains why.

   After all cases pass, run the [final checks](#retests-and-final-checks).

## Family Notes and Settings

### RLE

- The reference is the managed `DicomRleCodec.cs` implementation. The C#
  harness contains a direct port with the fo-dicom buffer types replaced by
  `byte[]`, so DICOM container overhead is excluded on both sides.
- Layout rules: one segment per byte plane, most-significant byte first,
  segment offsets are even, and the final payload is padded to even length.
  Segments 0..n map to samples and bytes exactly as the reference does.
- Compare the encoded bytes. The Go encoder currently matches the reference
  byte for byte, including literal/replicate boundaries, segment offsets,
  and padding. Keep that check in the harness.
- Decode the reference-encoded corpus with both decoders and require exact
  reconstruction. Also round-trip Go-encoded frames through the Go decoder.
- Exercise run lengths on both sides of the 128-byte PackBits boundary,
  8/16-bit samples, one and three samples per pixel, interleaved and planar
  layouts, odd pixel counts, signed samples, palette color, and multi-frame
  data. The dicom-test2 corpus covers the 12/14-bit, signed, palette, and
  multi-frame combinations; the unit tests cover planar layouts and the
  PackBits boundary runs.
- The Go decoder uses pointer arithmetic only for strided writes after each
  run has been bounds-checked. This is a deliberate hot-path optimization;
  it must not be extended to unchecked input or output. Stride-1 runs are
  filled with an eight-byte pattern store, and strides 2 and 3 have dedicated
  segment loops (16-bit and RGB) that skip the generic per-run call.

### JPEG

- The reference is libjpeg-turbo through `Dicom.Native`.
- Cover Process 1, Process 2/4, Process 14, and Process 14 SV1. Align the
  effective settings: quality, chroma subsampling (the fo-dicom lossy color
  default is 4:2:2, while earlier Go runs used 4:4:4), RGB versus YCbCr
  output, optimized versus standard Huffman tables, restart interval,
  predictor, and point transform.
- Lossless syntaxes must restore the source exactly. Lossy syntaxes compare
  pixels with the agreed error metric; do not require byte equality with
  libjpeg-turbo output.
- Decode timing uses a frozen reference codestream. If the Go encoder output
  is not byte-identical, cross-decode it with the reference decoder before
  accepting a decode result.
- libjpeg-turbo writes no `COM` segment (only JFIF APP0), and the Go encoder
  matches that, so payload comparisons do not need comment normalization for
  this family.

### JPEG-LS

- The reference is CharLS through `Dicom.Native`.
- Cover lossless and near-lossless with the agreed NEAR values, 8/12/16-bit
  samples, signed and unsigned data, grayscale and color.
- For lossless, require exact pixels. For near-lossless, verify that the
  maximum sample error stays within NEAR. When signed samples cross the sign
  boundary, measure the error on the signed values as well as the unsigned
  code values.
- Decode timing uses a frozen reference codestream; cross-decode Go output
  with the reference decoder.
- CharLS writes a `COM` segment only when its `include_version_number` option
  is enabled; the default options used here do not enable it, and the Go
  encoder writes no comment. Confirm both sides agree when the family starts.

### JPEG 2000

- The reference is OpenJPEG through `Dicom.Native`.
- Cover lossless and lossy, 8/12/16-bit data, grayscale and color, multiple
  decomposition levels, code-block sizes, layers, progression orders, and
  rate settings. Record every effective parameter.
- Lossless streams must restore the source exactly. Lossy streams use the
  agreed reconstruction error.
- Decode timing uses a frozen reference codestream. Cross-decode both
  directions before accepting the result.
- Both encoders write a `COM` segment with their own default text
  (`go-dicom-codecs <version>`, where the version comes from the build). The
  reference writes its own version text, so set `Comment` / `BENCH_COMMENT` to
  the reference text (or normalize the segment) before comparing payloads byte
  for byte. See
  [reference-codec-adjustments.md](reference-codec-adjustments.md#6-com-comment-marker-alignment).

## Current RLE Baseline

Three whole-family runs per side, interleaved, on Windows 10.0.26300, Intel
Core Ultra 9 185H, Go 1.27.4, .NET 10.0.403, Release builds. Both processes
were pinned to logical CPU 1. Five rounds per case and direction, each round
lasting at least 5 ms and running at least eight operations. The fastest
round per case across the three runs is shown. `ratio` is Go time divided by
C# time.

All 99 cases pass the `1.00` gate: worst encode ratio 0.95, worst decode
ratio 0.95; geomean encode 0.67, decode 0.64. The 78 dicom-test2 frames add
12/14-bit, signed, palette-color, odd-size, and multi-frame cases that the
derived fixtures do not cover.


Derived fixtures (21)

| Case | Raw bytes | Go enc ms | C# enc ms | enc ratio | Go dec ms | C# dec ms | dec ratio |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| mono8_128x128 | 16,384 | 0.020 | 0.052 | 0.39 | 0.005 | 0.013 | 0.38 |
| mono8_256x256 | 65,536 | 0.057 | 0.170 | 0.34 | 0.016 | 0.048 | 0.32 |
| mono8_512x512 | 262,144 | 0.249 | 0.666 | 0.37 | 0.078 | 0.219 | 0.36 |
| mono8_960x540 | 518,400 | 0.408 | 1.218 | 0.34 | 0.156 | 0.385 | 0.41 |
| mono8_1920x1080 | 2,073,600 | 5.803 | 10.161 | 0.57 | 1.703 | 2.284 | 0.75 |
| mono16_128x128 | 32,768 | 0.041 | 0.095 | 0.43 | 0.012 | 0.030 | 0.39 |
| mono16_256x256 | 131,072 | 0.109 | 0.318 | 0.34 | 0.040 | 0.105 | 0.38 |
| mono16_512x512 | 524,288 | 0.521 | 1.272 | 0.41 | 0.175 | 0.320 | 0.55 |
| mono16_888x459 | 815,184 | 1.853 | 2.351 | 0.79 | 0.607 | 0.703 | 0.86 |
| mono12_256x256 | 131,072 | 0.118 | 0.237 | 0.50 | 0.040 | 0.080 | 0.50 |
| mono12_512x512 | 524,288 | 0.501 | 1.007 | 0.50 | 0.172 | 0.315 | 0.55 |
| mono12_888x459 | 815,184 | 1.093 | 1.774 | 0.62 | 0.647 | 0.831 | 0.78 |
| rgb8_128x128 | 49,152 | 0.055 | 0.107 | 0.51 | 0.015 | 0.029 | 0.53 |
| rgb8_256x256 | 196,608 | 0.172 | 0.365 | 0.47 | 0.051 | 0.119 | 0.43 |
| rgb8_512x512 | 786,432 | 0.751 | 1.575 | 0.48 | 0.237 | 0.498 | 0.48 |
| rgb8_960x540 | 1,555,200 | 1.233 | 2.901 | 0.42 | 0.469 | 0.990 | 0.47 |
| rgb8_1920x1080 | 6,220,800 | 18.272 | 24.559 | 0.74 | 6.274 | 7.222 | 0.87 |
| rgb16_96x80 | 46,080 | 0.049 | 0.072 | 0.69 | 0.013 | 0.024 | 0.56 |
| mono16_96x80 | 15,360 | 0.017 | 0.033 | 0.50 | 0.009 | 0.009 | 0.93 |
| mono8_96x80 | 7,680 | 0.006 | 0.015 | 0.42 | 0.003 | 0.004 | 0.77 |
| rgb8_96x80 | 23,040 | 0.017 | 0.040 | 0.42 | 0.009 | 0.012 | 0.76 |

dicom-test2 frames (78)

| Case | Raw bytes | Go enc ms | C# enc ms | enc ratio | Go dec ms | C# dec ms | dec ratio |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| dt2_1_f00 | 815,184 | 1.868 | 2.439 | 0.77 | 0.616 | 0.657 | 0.94 |
| dt2_2_f00 | 426,144 | 0.533 | 0.737 | 0.72 | 0.141 | 0.253 | 0.56 |
| dt2_3_f00 | 524,288 | 0.876 | 1.233 | 0.71 | 0.330 | 0.409 | 0.81 |
| dt2_4_f00 | 524,288 | 0.875 | 1.034 | 0.85 | 0.313 | 0.338 | 0.93 |
| dt2_5_f00 | 937,200 | 1.117 | 1.874 | 0.60 | 0.437 | 0.726 | 0.60 |
| dt2_6_f00 | 165,888 | 0.312 | 0.386 | 0.81 | 0.098 | 0.122 | 0.81 |
| dt2_6_f01 | 165,888 | 0.282 | 0.408 | 0.69 | 0.109 | 0.146 | 0.75 |
| dt2_6_f02 | 165,888 | 0.274 | 0.379 | 0.72 | 0.109 | 0.119 | 0.92 |
| dt2_6_f03 | 165,888 | 0.313 | 0.404 | 0.77 | 0.118 | 0.133 | 0.88 |
| dt2_6_f04 | 165,888 | 0.313 | 0.374 | 0.83 | 0.109 | 0.150 | 0.73 |
| dt2_6_f05 | 165,888 | 0.297 | 0.406 | 0.73 | 0.106 | 0.132 | 0.81 |
| dt2_6_f06 | 165,888 | 0.266 | 0.378 | 0.70 | 0.094 | 0.136 | 0.69 |
| dt2_7_f00 | 3,412,800 | 11.458 | 14.747 | 0.78 | 4.047 | 4.380 | 0.92 |
| dt2_8_f00 | 10,616,832 | 19.996 | 26.930 | 0.74 | 8.732 | 10.942 | 0.80 |
| dt2_8_f01 | 10,616,832 | 19.918 | 27.649 | 0.72 | 8.921 | 11.045 | 0.81 |
| dt2_8_f02 | 10,616,832 | 20.011 | 26.823 | 0.75 | 9.006 | 10.548 | 0.85 |
| dt2_9_f00 | 480,000 | 0.682 | 1.036 | 0.66 | 0.187 | 0.322 | 0.58 |
| dt2_9_f01 | 480,000 | 0.649 | 1.007 | 0.64 | 0.172 | 0.313 | 0.55 |
| dt2_9_f02 | 480,000 | 0.688 | 1.053 | 0.65 | 0.172 | 0.337 | 0.51 |
| dt2_9_f03 | 480,000 | 0.625 | 1.053 | 0.59 | 0.157 | 0.345 | 0.45 |
| dt2_9_f04 | 480,000 | 0.688 | 1.086 | 0.63 | 0.174 | 0.341 | 0.51 |
| dt2_9_f05 | 480,000 | 0.689 | 1.065 | 0.65 | 0.163 | 0.350 | 0.47 |
| dt2_9_f06 | 480,000 | 0.689 | 1.094 | 0.63 | 0.189 | 0.356 | 0.53 |
| dt2_9_f07 | 480,000 | 0.700 | 1.114 | 0.63 | 0.187 | 0.368 | 0.51 |
| dt2_9_f08 | 480,000 | 0.689 | 1.155 | 0.60 | 0.194 | 0.388 | 0.50 |
| dt2_9_f09 | 480,000 | 0.681 | 1.112 | 0.61 | 0.187 | 0.384 | 0.49 |
| dt2_9_f10 | 480,000 | 0.689 | 1.069 | 0.64 | 0.188 | 0.320 | 0.59 |
| dt2_9_f11 | 480,000 | 0.689 | 0.961 | 0.72 | 0.172 | 0.317 | 0.54 |
| dt2_9_f12 | 480,000 | 0.651 | 0.975 | 0.67 | 0.187 | 0.338 | 0.56 |
| dt2_9_f13 | 480,000 | 0.645 | 1.011 | 0.64 | 0.188 | 0.334 | 0.56 |
| dt2_9_f14 | 480,000 | 0.640 | 1.035 | 0.62 | 0.187 | 0.328 | 0.57 |
| dt2_9_f15 | 480,000 | 0.685 | 0.969 | 0.71 | 0.187 | 0.326 | 0.57 |
| dt2_9_f16 | 480,000 | 0.626 | 0.960 | 0.65 | 0.187 | 0.345 | 0.54 |
| dt2_9_f17 | 480,000 | 0.625 | 0.955 | 0.65 | 0.187 | 0.313 | 0.60 |
| dt2_9_f18 | 480,000 | 0.625 | 0.977 | 0.64 | 0.172 | 0.326 | 0.53 |
| dt2_9_f19 | 480,000 | 0.689 | 1.025 | 0.67 | 0.173 | 0.437 | 0.39 |
| dt2_9_f20 | 480,000 | 0.723 | 0.938 | 0.77 | 0.172 | 0.322 | 0.54 |
| dt2_9_f21 | 480,000 | 0.625 | 0.992 | 0.63 | 0.187 | 0.320 | 0.59 |
| dt2_9_f22 | 480,000 | 0.689 | 0.955 | 0.72 | 0.187 | 0.334 | 0.56 |
| dt2_9_f23 | 480,000 | 0.638 | 0.971 | 0.66 | 0.181 | 0.322 | 0.56 |
| dt2_9_f24 | 480,000 | 0.691 | 0.997 | 0.69 | 0.187 | 0.333 | 0.56 |
| dt2_9_f25 | 480,000 | 0.625 | 1.005 | 0.62 | 0.187 | 0.321 | 0.58 |
| dt2_9_f26 | 480,000 | 0.632 | 1.054 | 0.60 | 0.188 | 0.337 | 0.56 |
| dt2_10_f00 | 4,084,992 | 6.560 | 9.034 | 0.73 | 2.167 | 3.011 | 0.72 |
| dt2_11_f00 | 6,220,800 | 12.655 | 15.498 | 0.82 | 3.069 | 4.176 | 0.73 |
| dt2_11_f01 | 6,220,800 | 12.908 | 15.274 | 0.85 | 3.179 | 4.283 | 0.74 |
| dt2_11_f02 | 6,220,800 | 11.908 | 14.614 | 0.81 | 2.689 | 4.071 | 0.66 |
| dt2_11_f03 | 6,220,800 | 11.892 | 14.887 | 0.80 | 2.909 | 4.042 | 0.72 |
| dt2_11_f04 | 6,220,800 | 12.051 | 15.134 | 0.80 | 3.074 | 4.115 | 0.75 |
| dt2_11_f05 | 6,220,800 | 11.967 | 14.250 | 0.84 | 2.829 | 3.948 | 0.72 |
| dt2_11_f06 | 6,220,800 | 12.872 | 15.714 | 0.82 | 3.361 | 4.384 | 0.77 |
| dt2_11_f07 | 6,220,800 | 13.202 | 14.893 | 0.89 | 3.058 | 4.158 | 0.74 |
| dt2_11_f08 | 6,220,800 | 13.522 | 15.580 | 0.87 | 3.250 | 4.335 | 0.75 |
| dt2_11_f09 | 6,220,800 | 13.419 | 14.692 | 0.91 | 3.513 | 4.450 | 0.79 |
| dt2_11_f10 | 6,220,800 | 11.871 | 14.133 | 0.84 | 3.072 | 4.066 | 0.76 |
| dt2_11_f11 | 6,220,800 | 13.708 | 15.488 | 0.89 | 3.328 | 4.662 | 0.71 |
| dt2_11_f12 | 6,220,800 | 13.229 | 14.411 | 0.92 | 3.119 | 4.050 | 0.77 |
| dt2_11_f13 | 6,220,800 | 13.921 | 14.650 | 0.95 | 3.165 | 4.306 | 0.73 |
| dt2_11_f14 | 6,220,800 | 12.601 | 13.991 | 0.90 | 3.036 | 4.105 | 0.74 |
| dt2_11_f15 | 6,220,800 | 12.160 | 14.296 | 0.85 | 2.753 | 4.075 | 0.68 |
| dt2_11_f16 | 6,220,800 | 12.476 | 15.361 | 0.81 | 3.094 | 4.188 | 0.74 |
| dt2_11_f17 | 6,220,800 | 12.502 | 14.652 | 0.85 | 3.235 | 4.422 | 0.73 |
| dt2_11_f18 | 6,220,800 | 13.663 | 15.651 | 0.87 | 3.521 | 4.653 | 0.76 |
| dt2_11_f19 | 6,220,800 | 12.318 | 15.360 | 0.80 | 3.069 | 4.346 | 0.71 |
| dt2_11_f20 | 6,220,800 | 12.784 | 13.979 | 0.91 | 3.006 | 4.314 | 0.70 |
| dt2_11_f21 | 6,220,800 | 11.083 | 14.070 | 0.79 | 2.628 | 3.988 | 0.66 |
| dt2_11_f22 | 6,220,800 | 11.644 | 15.564 | 0.75 | 2.759 | 4.273 | 0.65 |
| dt2_11_f23 | 6,220,800 | 10.911 | 13.450 | 0.81 | 2.629 | 4.185 | 0.63 |
| dt2_11_f24 | 6,220,800 | 11.601 | 13.487 | 0.86 | 2.767 | 3.947 | 0.70 |
| dt2_11_f25 | 6,220,800 | 12.350 | 14.828 | 0.83 | 3.040 | 4.093 | 0.74 |
| dt2_11_f26 | 6,220,800 | 11.162 | 14.439 | 0.77 | 2.751 | 4.212 | 0.65 |
| dt2_16_f00 | 6,220,800 | 16.305 | 22.087 | 0.74 | 5.995 | 6.335 | 0.95 |
| dt2_24_f00 | 6,220,800 | 18.225 | 24.057 | 0.76 | 6.260 | 7.064 | 0.89 |
| dt2_60_f00 | 6,220,800 | 16.982 | 21.447 | 0.79 | 5.919 | 6.454 | 0.92 |
| dt2_70_f00 | 6,220,800 | 17.891 | 24.137 | 0.74 | 6.376 | 7.638 | 0.83 |
| dt2_80_f00 | 3,145,728 | 2.375 | 4.586 | 0.52 | 0.875 | 1.659 | 0.53 |
| dt2_90_f00 | 4,915,200 | 6.198 | 8.570 | 0.72 | 1.625 | 2.785 | 0.58 |
| dt2_99_f00 | 4,268,700 | 3.335 | 6.232 | 0.54 | 1.686 | 2.629 | 0.64 |

The C# numbers move with CPU state; rerun both harnesses before quoting the
table. The Go encoder matches the reference byte for byte on every case, and
the Go harness fails a case on any payload difference. Go decodes the
reference corpus exactly for every case, and the reference decoder
round-trips the same payloads, which are also the Go payloads.

JPEG, JPEG-LS, and JPEG 2000 remain to be benchmarked and optimized. Their
tables belong here once their families are complete.

## Retests and Final Checks

- Report pass, fail, missing, and incompatible reference cases separately.
  Use aggregate figures for trends only; the gate applies per case.
- Repeat borderline or unstable cases with the same builds, CPU, raw input,
  and shared codestream. Increase the round length equally on both sides.
  Keep the original rounds and log any independently verified interference.
  If interference invalidates a round, repeat that round for both
  implementations. Combine valid rounds by operation count and use the
  minimum valid round for the gate.
- Optimize only cases above the tolerance. Rerun the family's full matrix and
  the byte/cross-decode checks after changing codec behavior or performance.
- Test both public DICOM paths: decode Go-encoded files with fo-dicom and
  fo-dicom-encoded files with Go. Check the transfer syntax, frame
  boundaries, Pixel Data, dimensions, bit depth, signedness, Photometric
  Interpretation, and Planar Configuration.
- Run formatting, vet, tests, and lint after the interoperability checks:

  ```powershell
  gofmt -l ./codec ./rle ./jpeg ./jpegls ./jpeg2000 ./examples
  go vet ./codec/... ./rle/... ./jpeg/... ./jpegls/... ./jpeg2000/... ./examples/...
  go test ./codec/... ./rle/... ./jpeg/... ./jpegls/... ./jpeg2000/... ./examples/...
  golangci-lint run --timeout=10m ./codec/... ./rle/... ./jpeg/... ./jpegls/... ./jpeg2000/... ./examples/...
  ```

- Archive the extraction manifest, build and codec settings, input and
  codestream hashes, per-round data, summaries, and cross-decode results
  under the ignored `.cache/benchcmp/` directory. Do not create another cache
  directory. Exclude source DICOM files, extracted pixels, and patient
  metadata from shared replay packages.

## Running the Benchmarks

The harness lives under the ignored `.cache/benchcmp/` directory and is not
committed. It needs .NET 10, Python 3, and the fo-dicom.Codecs checkout with
its native `Dicom.Native.dll`. That DLL must be the locally patched build
described in
[reference-codec-adjustments.md](reference-codec-adjustments.md); the harness
copies it from
`Native\Windows64\build_x64\bin\x64\Release\Dicom.Native\Dicom.Native.dll`.

```powershell
# 1. Extract raw frames and write the manifest.
go run .cache/benchcmp/dataset/main.go -out .cache/benchcmp/data

# 1b. Append every frame of D:\dicom-test2 (decoded once with pydicom and
#     imagecodecs) and rewrite the manifest.
python .cache/benchcmp/extract_test2.py

# 2. Build and run the managed/native reference. This also writes the
#    reference codestreams used by the Go decode benchmark.
dotnet build .cache/benchcmp/csharp/BenchCmp.csproj -c Release
dotnet .cache/benchcmp/csharp/bin/Release/net10.0/BenchCmp.dll `
  --data .cache/benchcmp/data --family rle

# 3. Run the Go codec on the same manifest and reference codestreams.
go run .cache/benchcmp/gobench/main.go -data .cache/benchcmp/data -family rle

# 4. Compare elapsed time per file and direction. The CSV is optional.
python .cache/benchcmp/compare.py `
  .cache/benchcmp/data/csharp-results-rle.jsonl `
  .cache/benchcmp/data/go-results-rle.jsonl `
  --csv .cache/benchcmp/data/rle-compare.csv
```

Replace `rle` with `jpeg`, `jpegls`, or `jpeg2000` once those families are
ready. Keep the two implementations in separate processes and run them
serially. Repeat steps 2 and 3 three times with distinct `--out` files, then
merge the fastest round per case with `merge_min.py` before comparing:

```powershell
python .cache/benchcmp/merge_min.py ".cache/benchcmp/data/rle-c-ext?.jsonl" `
  .cache/benchcmp/data/rle-c-ext-min.jsonl
python .cache/benchcmp/merge_min.py ".cache/benchcmp/data/rle-go-ext?.jsonl" `
  .cache/benchcmp/data/rle-go-ext-min.jsonl
python .cache/benchcmp/compare.py `
  .cache/benchcmp/data/rle-c-ext-min.jsonl `
  .cache/benchcmp/data/rle-go-ext-min.jsonl `
  --csv .cache/benchcmp/data/rle-ext-compare.csv
```

For focused work, `go test -bench` is useful for a codec kernel, but its
numbers are not the acceptance result. The acceptance result is the
file-level comparison from the two harnesses above.

### Reducing Measurement Noise

A shared developer machine drifts by tens of percent between runs. Keep the
following fixed for every recorded run:

- Plug the machine in, use the high-performance power plan, and close games,
  browsers playing video, compilers, and other benchmarks. Do not run another
  harness or test suite while a timed run is active; the harnesses run the two
  implementations in separate processes, serially.
- Pin each process to the same logical CPU immediately after it starts. On
  hybrid CPUs stay off the E-cores; logical CPU 1 has been stable here:

  ```powershell
  $p = Start-Process <exe> -ArgumentList <args> -NoNewWindow -PassThru `
    -RedirectStandardError run.err
  $p.ProcessorAffinity = [IntPtr]2   # logical CPU 1
  $p.WaitForExit()
  ```

- Alternate whole-family runs: C# run 1, Go run 1, C# run 2, Go run 2, C# run
  3, Go run 3. Merge the fastest round per case from the three runs per side.
  Record the start and end time of every process.
- Keep the batch and round policy identical on both sides: five rounds per
  case and direction, each round at least 5 ms and at least eight operations,
  with the batch doubled until both hold. Force a collection per case.
- Do not use a single-case `BENCH_ONLY` run as an acceptance result; warm-up
  and frequency state differ from a whole-family run. Use it only to diagnose
  a case, and repeat whole-family runs for the recorded result.
- If a case remains unstable, repeat the whole family and keep the minimum;
  do not tune the case or the gate to make it pass.

## Notes from Earlier Tests

- Earlier runs of this document were copied from a Rust project. They used
  Rust, Cargo, `1.05`, and MB/s. The gate here is Go versus the fo-dicom
  reference, a per-family ratio band, and elapsed time per file and
  direction.
- Very short operations produced zero readings on the Windows Go timer when a
  round lasted less than a few milliseconds. Rounds now last at least 5 ms,
  the harness doubles the batch when necessary, and each round runs at least
  eight operations.
- The Go RLE encoder writes literal runs directly into the final buffer and
  splits them at the 128-byte PackBits boundary; one- and two-byte literal
  runs skip the generic run emitter. The decoder bounds-checks each run, then
  writes strided samples through unrolled pointer stores, fills contiguous
  runs with an eight-byte pattern store, and uses dedicated stride-2 and
  stride-3 segment loops (16-bit and RGB) so short runs stay out of the
  generic run loop. This removed the temporary buffer, repeated copies, and
  per-byte bounds checks that dominated 16-bit and RGB decoding.
- RLE output sizes and segment offsets must match the reference exactly.
  Encoders for the native codec families are not required to emit the same
  bytes as libjpeg-turbo, CharLS, or OpenJPEG; cross-decode and pixel checks
  decide correctness there.
- The native HTJ2K path can emit substantial empty padding. If HTJ2K is
  added, identify padding from the codestream structure rather than
  zero-valued bytes, and record file size separately from codec speed.
- The reference fo-dicom.Codecs checkout is patched locally for HTJ2K output
  sizing and sample precision; see
  [reference-codec-adjustments.md](reference-codec-adjustments.md). The HTJ2K
  `COM` version text still differs between the Go encoder and the reference,
  so codestream comparisons must align or strip that segment first.
