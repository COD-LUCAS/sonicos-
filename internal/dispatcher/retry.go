package dispatcher

import "time"

const (
	// DefaultFallbackTimeout bounds the single fallback send attempt.
	DefaultFallbackTimeout = 30 * time.Second
	// MaxAttempts is the total number of send attempts (initial + fallback).
	MaxAttempts = 2
)
