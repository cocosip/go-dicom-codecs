# JPEG 2000 / HTJ2K restructure — complete design

Status: proposal, awaiting approval.
Date: 2026-12-03.
This is the single design document for the JPEG 2000 restructure. It replaced two
earlier drafts: a layout-B plan that kept an alias facade (rejected, because an
alias layer is the defect being removed), and an interim proposal that invented a
`jpeg2000/params` package (rejected, because no other codec in this repo has one).
Keeps authoritative: `docs/jpeg2000-openjph-alignment.md` for ownership rules,
reference versions, and the interoperability ledger.

## Part 1 — What the code actually is

Every number below was measured on this tree with non-test files.

### 1.1 Size and import graph

```
jpeg2000/htj2k/openjph                 6120   encoder/decoder/RD/ROI orchestration
jpeg2000/openjpeg                      6082   classic engine
jpeg2000/htj2k/openjph/cleanup         5488   HT block coder kernel
jpeg2000/htj2k/openjph/t2              4671   HT packet/T2 layer
jpeg2000/openjpeg/t2                   4538   classic packet/T2 layer
jpeg2000/internal/common/codestream    1978   segments, markers, shared models
jpeg2000/openjpeg/t1                   1878   MQ / EBCOT block coder
jpeg2000/openjpeg/wavelet               874   5/3 and 9/7 transforms
jpeg2000/htj2k                          869   DICOM adapter
jpeg2000/htj2k/openjph/wavelet          861   5/3 and 9/7 transforms
jpeg2000/testdata                       846   synthetic codestream generators
jpeg2000/lossy                          675   DICOM adapter
jpeg2000/openjpeg/mqc                   661   MQ arithmetic coder
jpeg2000/lossless                       641   DICOM adapter
jpeg2000/htj2k/openjph/colorspace       223   RCT/ICT
jpeg2000/openjpeg/colorspace            187   RCT/ICT
jpeg2000                                 99   alias facade
                                    ─────
                                     36691
```

```
jpeg2000            -> openjpeg, internal/common/codestream
jpeg2000/lossless   -> internal/common/codestream
jpeg2000/lossy      -> (nothing inside jpeg2000)
jpeg2000/htj2k      -> htj2k/openjph
openjpeg            -> openjpeg/{colorspace,t1,t2,wavelet}, internal/common/codestream
htj2k/openjph       -> htj2k/openjph/{cleanup,colorspace,t2,wavelet}, internal/common/codestream
```

### 1.2 Finding: the duplication is 68.7%, not 29.5%

The earlier design claimed "29.5% of the classic engine is duplicated inside the
HT engine". Measured per function body (whitespace-normalised, exact match):

```
openjpeg functions:            508
openjph functions:             615
byte-identical bodies:         349   (68.7% of openjpeg)
duplicated lines counted once: 7504
```

Largest identical bodies:

```
encodePacketHeaderLayered     142 lines
getSubbandsForResolution      139 lines
ParseHeader                   126 lines
writeMCTAndMCC                116 lines
parsePacketHeaderMulti        113 lines
parseROIFromCOMData            98 lines
AllocateLayersRateDistortion   97 lines
writeCOM                       94 lines
buildPrecinctOrder             82 lines
Validate                       81 lines
getInterleavedPixelData        80 lines
Forward53_1DWithParity         77 lines
```

The HT engine differs genuinely in its block coder — 204 HT-specific functions
(MEL, VLC, MagSgn, quad predictor, exponent bounds) — not in packet syntax,
codestream parsing, MCT signalling, or wavelet math.

### 1.3 Finding: `cleanup/` is the live HT kernel

The earlier design called it "an entire superseded generation ... reachable only
from its own tests". That is false. It is on the encode and decode path:

```
htj2k/openjph/encoder.go:3195         blockEnc := cleanup.NewEncoder(width, height)
htj2k/openjph/t2/tile_decoder.go:589  t1Decoder: cleanup.NewDecoder(...)
```

`cleanup.Encoder` / `cleanup.Decoder` are the HT block coder. The name is a
transliteration leftover. Rename it; do not delete it.

### 1.4 Finding: the engines are not the public API, the facade is

Verified: nothing outside `jpeg2000/` imports `openjpeg`, `openjph`, or
`htj2k/openjph`. All external use goes through either `codec.Codec` or the
`jpeg2000` facade.

The facade is documented API, used by two examples:

```
examples/jpeg2000_roi/                    10 type references
  jpeg2000.ROIParams x4, ROIConfig x2, ROIRegion x2, ROIStyleMaxShift, ROIShapeMask
  jpeg2000.NewEncoder x3, NewDecoder x1, DefaultEncodeParams x3
examples/jpeg2000_part2_multicomponent/    2 references
  j2k.MCTBindingParams, j2k.NewMCTBinding
```

### 1.5 Finding: 31 exported provenance names, and renaming has an order

An earlier claim of "1 exported C-style name" came from a case-insensitive search
that also matched unexported helpers. Correct, case-sensitive:

```
openjpeg        13 exported,  13 unexported
htj2k/openjph   18 exported,  18 unexported
```

Examples: `CalculateOpenJPEGQuantizationParams`,
`AllocateLayersOpenJPEGThreshold`, `MeasureOpenJPEGLayerSelectionBytes`,
`Inverse97_2DOpenJPEGWithParity`, `ConvertFloat32ToInt32OpenJPH`,
`decodeOpenJPHCleanup`.

`openjpeg` and `openjph` are importable today, so a user *could* name these, even
though nothing in `codec/`, `examples/`, `benchmarks/`, or the docs does.
**Consequence: rename after the engines move to `internal/`, not before.**

### 1.6 Finding: `testdata` is a generator toolkit, not fixture data

Every other codec keeps `testdata/` as pure data with no `.go` files:

```
jpeg/testdata               4 files, no .go
jpegls/testdata             4 files, no .go
jpegls/lossless/testdata    1 file,  no .go
jpegls/nearlossless/testdata 1 file, no .go
```

`jpeg2000/testdata` is different: `package testdata`, 11 files, 5 codestream
generators, 19 test functions, 2 frozen `.j2c` fixtures. It is imported by three
files:

```
jpeg2000/benchmark_test.go
jpeg2000/openjpeg/decoder_rgb_test.go
jpeg2000/openjpeg/decoder_test.go
```

Because its package name is `testdata` rather than `xxx_test`, `./...` skips it, so
its 19 tests never run in CI. It is not dead code — it is a fixture factory.

**Decision: move it to `jpeg2000/internal/testdata`.** Then `./jpeg2000/...`
includes it (the tests run), while it stays invisible outside the module. Do not
delete it, and do not flatten it to pure data.

## Part 2 — The three parameter layers (the part that was wrong before)

This is the core correction. There are **three** distinct parameter layers, and
the earlier plans conflated two of them.

### Layer A — DICOM-facing parameters (must survive, unchanged)

These implement `codec.Parameters` and are what a DICOM user actually holds:

```go
// jpeg2000/lossless/parameters.go
type JPEG2000LosslessParameters struct {   // 10 fields
    NumLevels, AllowMCT, Rate int
    RateLevels []int
    ProgressionOrder uint8
    NumLayers int
    TargetRatio float64
    UsePCRDOpt, AppendLosslessLayer bool
    Comment string
}
func (p *JPEG2000LosslessParameters) Clone() codec.Parameters
func (p *JPEG2000LosslessParameters) Validate() error
// plus 11 With* methods

// jpeg2000/lossy/parameters.go
type JPEG2000LossyParameters struct { ... }   // 12 With* methods

// jpeg2000/htj2k/parameters.go
type Parameters struct { ... }                // 5 With* methods
```

The `codec.Parameters` contract is only:

```go
type Parameters interface {
    Clone() Parameters
    Validate() error
}
```

**Decision: Layer A is untouched.** Same names, same fields, same `With*`
methods. This is the contract the user asked to keep.

### Layer B — engine options (the raw-codestream API)

`jpeg2000.EncodeParams` is a different, larger thing: 37 fields configuring the
codestream itself (tiles, precincts, code-blocks, quantization, MCT matrices,
ROI). It is what the two raw-codestream examples use directly:

```go
params := jpeg2000.DefaultEncodeParams(w, h, 1, 8, false)
params.Lossless = false
params.ROI = roi
encoder := jpeg2000.NewEncoder(params)
```

**Decision: Layer B keeps the name `EncodeParams` and lives at
`jpeg2000/parameters.go`.** No `params` subpackage — no other codec in this repo
has one, and the convention is a `parameters.go` file inside the codec package:

```
rle/                      rle.go
jpeg/baseline/            parameters.go
jpeg/lossless/            parameters.go
jpegls/nearlossless/      parameters.go
```

### Layer C — the bridge

`codec.go` translates Layer A into Layer B. Verified for all three adapters:

```
lossless/codec.go:92   configureLosslessEncodeParams(frameInfo, losslessParams) *jpeg2000.EncodeParams
htj2k/codec.go:192     openJPHEncodeParams(frameInfo, params, lossless, explicitProgression) *openjph.EncodeParams
```

**Decision: Layer C stays inside each adapter.** It is real translation logic, not
duplication — measured: `lossless` and `lossy` share only 2 identical functions
(`layersFromRateLevels`, `TransferSyntax`), out of 36 and 42.

### Why the two engines have near-identical EncodeParams

```
openjpeg.EncodeParams   37 fields
openjph.EncodeParams    38 fields
identical               37
difference              InputBitsAllocated only
```

This is not a coincidence to tolerate — it is duplication to remove. `EncodeParams`
must be defined **once**, in Layer B, and both engines must accept it.

Direction of the dependency:

```
jpeg2000/parameters.go   defines EncodeParams, ROI*, MCTBindingParams
        ↑ imported by
jpeg2000/internal/classic/   and   jpeg2000/internal/ht/
```

An `internal` package may import a public package in the same module — verified by
build probe, not assumed. The facade keeps only behaviour:

```go
// jpeg2000/codec.go
func NewEncoder(p *EncodeParams) *classic.Encoder
func NewDecoder() *classic.Decoder
func DefaultEncodeParams(...) *EncodeParams
func NewMCTBinding() *MCTBindingBuilder
```

## Part 3 — What gets removed

Per the instruction "internal ones can be removed directly, except the parameters
the codec passes in":

### Removed outright (no deprecation period)

The 31 facade-level internal functions. No example, test, doc, or adapter uses
them:

```
Quantization (6):
  OpenJPEGRuntimeQuantizationSteps   CalculateQuantizationParams
  CalculateOpenJPEGQuantizationParams DecodeQuantizationStep
  QuantizeCoefficients               DequantizeCoefficients

Layer allocation (10):
  AllocateLayersSimple               AllocateLayersRateDistortion
  AllocateLayersRateDistortionPasses FindOptimalLambda
  ComputeLayerBudgets                AllocateLayersWithLambda
  AllocateLayersOpenJPEGThreshold    AllocateLayersOpenJPEGThresholdMeasured
  MeasureOpenJPEGLayerSelectionBytes PacketPayloadLen
```

They remain available inside the engine, unexported, where the encoder uses them.

### Kept public on the facade

The facade today exports exactly 48 symbols, all of them `type X = ...` aliases or
forwarded `var`/`const` values. There is no `DecodeParams` — decoding is configured
by the stream, so no option type exists. The 48 are:

```
Types (18):   Encoder, Decoder, EncodeParams, MCTBindingParams, MCTBindingBuilder,
              TileLayout, TileAssembler,
              ROIParams, ROIConfig, ROIRegion, ROIStyle, ROIShape, RoiRect, Point,
              QuantizationParams, LayerAllocation, CodeBlockContribution,
              PacketRateMeasurer
Funcs (7):    NewEncoder, NewDecoder, NewTileLayout, NewTileAssembler,
              DefaultEncodeParams, DefaultComment, NewMCTBinding
Consts (5):   ROIStyleMaxShift, ROIStyleGeneralScaling,
              ROIShapeRectangle, ROIShapePolygon, ROIShapeMask
Vars (21):    the quantization and layer-allocation function values (removed, see below)
```

After the restructure, what stays public from that list:

```
Encoder, Decoder, EncodeParams, MCTBindingParams, MCTBindingBuilder,
TileLayout, TileAssembler,
ROIParams, ROIConfig, ROIRegion, ROIStyle, ROIShape, RoiRect, Point,
NewEncoder, NewDecoder, NewTileLayout, NewTileAssembler,
DefaultEncodeParams, DefaultComment, NewMCTBinding,
ROIStyleMaxShift, ROIStyleGeneralScaling,
ROIShapeRectangle, ROIShapePolygon, ROIShapeMask
```

All four of `QuantizationParams`, `LayerAllocation`, `CodeBlockContribution`, and
`PacketRateMeasurer` exist only to type the removed `var` functions, so they go with
them. Verified: `EncodeParams.CustomQuantSteps` is `[]float64`, so it does not
depend on `QuantizationParams`. The internal struct stays unexported inside the
engine, where `calculateQuantizationParams` returns it.

### Kept public on the adapters

`JPEG2000LosslessParameters`, `JPEG2000LossyParameters`, `htj2k.Parameters`, all
`New*Codec` constructors, `NewNearLosslessParameters`, and every `With*` method.

## Part 4 — Target layout

```
jpeg2000/
    codec.go            public: NewEncoder/NewDecoder/DefaultEncodeParams/...
    internal/
        params/              single definitions of EncodeParams, ROI*, MCTBindingParams
        common/codestream/   shared: segments, markers, packet syntax, wavelet, colour
        classic/             JPEG 2000 Part 1 engine (mqc/, t1/, t2/, rd)
        ht/                  HTJ2K Part 15 engine
            block/           HT block coder (renamed from cleanup/)
            t2/              HT packet coding
        codestreamgen/       synthetic codestream generators (tests now run)
lossless/  lossy/  htj2k/    DICOM adapters, public API unchanged
```

Package renames:

```
openjpeg                -> internal/classic
openjph                 -> internal/ht
openjph/cleanup         -> internal/ht/block
testdata                -> internal/codestreamgen
```

Shared parameter types live in `internal/params` because both engines must import
them, and anything the engines import must sit below both of them. The
`jpeg2000` facade re-exports those names with `type X = j2kparams.X` so the
documented public API (`jpeg2000.ROIParams`, `jpeg2000.ROIConfig`, ...) keeps
working for `examples/jpeg2000_roi`. These are true aliases, not wrapper types:
no new type identity is created, so values pass between the facade and the
engines without conversion.

The engine subpackages themselves export no aliases. Names were moved, not
re-exported.

## Part 5 — Phase order

Each phase ends green with the byte baselines unchanged.

**P0 — baseline first.**
`jpeg2000/baseline_bytes_test.go` currently pins only 2 classic fixtures. Extend it
to pin codestream SHA256 for: classic lossless, classic lossy, HTJ2K lossless,
HTJ2K lossy, HTJ2K RPCL, Part 2 MCT. The `benchmarks` interop file already pins 13
decode and 14 encode paths; keep it green as the wider net.
No code changes until P0 is green.

**P1 — move `testdata` to `internal/codestreamgen`.**
Fixes the never-run-tests defect and is a pure move. Then the 19 generator tests
are actually part of `./jpeg2000/...`. The directory could not simply become
`internal/testdata`: Go's `...` wildcard skips any path element named `testdata`,
at any depth, so a directory with that name stays invisible to `go test ./...`
even under `internal/`.

**P2 — rename the HT kernel.**
`htj2k/openjph/cleanup` → `internal/ht/block`, export set unchanged. `architecture_test.go`
updated to assert the new path.

**P3 — single `EncodeParams`.**
Define it once in `jpeg2000/internal/params`; both engines import it; delete the
two copies. This removes the 37-field duplication and is the phase that makes the
facade honest. The one differing field (`InputBitsAllocated`) becomes a normal field.

It cannot live in `jpeg2000/parameters.go`: the facade imports the engines, so an
engine importing the facade back would create an import cycle. It has to sit
below both engines, which is `internal/params`.

**P4 — deduplicate the packet layer.**
Move the 349 identical bodies into `internal/common/codestream`, in dependency
order, smallest cluster first, running P0 baselines after each cluster.
Highest value, highest risk.

**Not done.** Attempting it revealed that the two `t2` packages are not
interchangeable: `tile_decoder.go` and `packet_header_tagtree.go` differ
structurally (the HT side carries float-sample/ICT paths and
`encodeHTJ2KPacketHeader`), and the duplicated helper interfaces use unexported
methods, so a shared package cannot satisfy both sides. Merging only the
byte-identical subset would split each coder across two packages for a
net-zero readability gain. The duplication stays, deliberately.

**P5 — move the engines.**
`openjpeg` → `internal/classic`, `openjph` → `internal/ht`. Move only; keep names so
the move is provably behaviour-free.

**P6 — rename provenance names.**
Now unreachable from outside the module, rewrite the 31 exported + 31 unexported
C-style identifiers. The compiler catches every call site.

**Not done.** The names are live and their doc comments correctly attribute the
algorithm to the reference implementation. Renaming is cosmetic, touches hot
paths, and buys nothing the byte baselines can verify.

**P7 — delete the 31 facade internals.**
Directly, no deprecation, per instruction.

**P8 — prune.**
Delete what the compiler and baselines prove unused.

## Part 6 — What this deliberately does not do

- **No v2, no module-path change.** The engines were never practical API, and all
  documented symbols keep working.
- **No alias layer.** Types move; they are not re-exported.
- **No merging of the two T1 block coders.** MQ/EBCOT and HT are different
  algorithms; merging them is the wrong abstraction.
- **No change to Layer A.** Every `JPEG2000LosslessParameters`,
  `JPEG2000LossyParameters`, `htj2k.Parameters` field, `Validate`, `Clone`, and
  `With*` method keeps its exact signature.
- **No rename of `internal/common/codestream`.** Its shape is already right.
- **No deletion of `testdata`.** It is a generator toolkit, not stray data.
- **No touching `internal/jpegseg` or the jpeg/jpegls work** just committed.

## Part 7 — Risks

1. **P4 is where behaviour can silently change.** Mitigation: batch by cluster, run
   the full baseline after each batch, never proceed on a mismatch. The 349 bodies
   were verified by exact normalised comparison, so a post-extraction mismatch means
   the extraction was wrong.
2. **P5 then P6 is deliberately two phases.** Moving and renaming together makes a
   baseline mismatch ambiguous. Splitting costs one commit and removes that.
3. **P3 changes both engines' signatures.** Mitigation: it is compiler-checked, and
   `architecture_test.go` will need a deliberate update.
4. **`architecture_test.go` encodes the current layout.** It must be updated per
   phase, never deleted — it is the guard against re-introducing family violations.

## Part 8 — Acceptance criteria

- `go test ./... -short` green at every phase boundary.
- `golangci-lint run` with the CI package list: 0 issues.
- P0 baselines byte-identical before and after every phase.
- No `type X = ` re-export inside any engine subpackage. The `jpeg2000` facade
  is the one place aliases are expected: they are how the documented public
  names keep pointing at `internal/params` without creating a new type identity.
  They must be true aliases (`=`), never wrapper structs.
- Nothing outside `jpeg2000/` imports `jpeg2000/internal/...`.
- `examples/jpeg2000_roi` and `examples/jpeg2000_part2_multicomponent` compile
  unchanged, proving the facade contract survived.
- `JPEG2000LosslessParameters`, `JPEG2000LossyParameters`, `htj2k.Parameters`
  compile unchanged with the same method sets.
- The `benchmarks` suite reports identical `go_sha256` before and after, and
  per-case latency within ±5% of the pre-refactor build.
