package domain

import "errors"

var (
	ErrFingerprintMismatch = errors.New("request fingerprint mismatch")
	ErrRequestFailed       = errors.New("previous request failed or timed out")
	ErrVersionConflict     = errors.New("record was modified concurrently")
)
