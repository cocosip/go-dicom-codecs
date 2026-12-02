// Package openjph implements the HTJ2K (ISO/IEC 15444-15) codestream
// machinery used by this module's htj2k codecs, modelled on the OpenJPH
// reference implementation.
//
// It owns the pieces that the plain JPEG 2000 path does not need: high
// throughput block coding parameters, MCT/MCC/MCO transform signalling,
// rate-distortion and quantization settings that OpenJPH records in the
// codestream, and Region of Interest (ROI) configuration.
//
// The package deals in codestream-level structures. Frame-level plumbing,
// pixel layout, and DICOM transfer syntax handling stay with the htj2k codec
// packages that call into it.
package openjph
