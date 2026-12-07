# Repository Guidelines

## Project Structure & Module Organization

This is a Go module for DICOM image codecs. Core interfaces and shared errors live in `codec/`. Codec families live in `rle/`, `jpeg/`, `jpegls/`, and `jpeg2000/`. Usage examples are under `examples/`. Keep regression tests and their fixtures beside the package they verify in package-local `testdata/` directories. Performance fixtures, the extraction command, and the C/C++ comparator live in `benchmarks/`. See [performance validation](docs/codec-performance-validation.md).

## Build, Test, and Development Commands

- `go mod download` downloads module dependencies.
- `go mod verify` checks cached dependencies against `go.sum`.
- `go test ./...` runs the main test set.
- `go test -race -short -timeout 30m -coverprofile=coverage.out -covermode=atomic ./codec/... ./internal/... ./jpeg/... ./jpeg2000/... ./jpegls/... ./rle/...` mirrors CI coverage and race checks. Run the performance benchmark locally.
- `examples/` holds demo programs only and must not contain unit tests; CI compiles it but does not run tests there.
- `go vet ./...` runs static vet checks.
- `golangci-lint run --timeout=10m ./...` runs the configured lint suite.

## Coding Style & Naming Conventions

Use standard Go formatting: run `gofmt` on edited files and keep imports organized. Package names should be short, lowercase, and match the codec area, such as `lossless`, `baseline`, `htj2k`, or `codestream`. Exported identifiers need clear doc comments when they are part of the public API. Prefer table-driven tests for codec matrices and keep transfer syntax UIDs or marker constants named descriptively.

## Testing Guidelines

Tests use Go's built-in `testing` package. Name files with `_test.go` and test functions as `TestXxx`. Add focused round-trip, boundary, malformed-input, and conformance tests for codec changes. Use `go test -run TestName ./path/...` for targeted work, then run the broader package set before submitting.

## Commit & Pull Request Guidelines

Recent history uses short conventional-style subjects, often with emoji prefixes, such as `fix: ...`, `style: ...`, `build(deps): ...`, and `ci(release): ...`. Keep commits scoped and imperative. Pull requests should describe the codec behavior changed, list verification commands run, and call out compatibility risks, especially for DICOM transfer syntax registration, lossy/lossless output, or performance-sensitive paths. Include benchmark output when touching hot encode/decode loops.

## Cache Directory
- The `.cache` directory is used for project build and package caching, and is already added to `.gitignore`. During testing and debugging, relevant caches can be configured under this directory. No additional cache directories should be created.
