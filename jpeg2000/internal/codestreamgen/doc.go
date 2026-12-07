// Package codestreamgen builds synthetic JPEG 2000 codestreams for tests.
//
// It exists so decoder, parser, and benchmark tests can exercise specific
// codestream shapes — single tile, multi-tile, multi-resolution, RGB — without
// committing a fixture for every combination.
//
// The generators emit minimal but structurally valid codestreams: real marker
// segments (SIZ, COD, QCD, SOT, SOD) with placeholder packet bodies. They are
// built to be parsed, not to be decoded back to the original pixels, so tests
// that need real image content use the committed fixtures in the family's
// testdata/baseline/ directory instead.
//
// The directory is named codestreamgen rather than testdata because Go's "..."
// wildcard skips any directory named testdata, which would keep these tests from
// ever running.
package codestreamgen
