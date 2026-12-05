package block

import "errors"

// Common errors for HTJ2K decoding
var (
	// ErrInsufficientData indicates not enough data to complete decoding
	ErrInsufficientData = errors.New("htj2k: insufficient data")
)
