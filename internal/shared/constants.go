// Package shared holds cross-cutting constants, errors, and aliases that do not
// belong to any single feature package.
package shared

import "time"

const (
	// DefaultCommandTimeout is the per-command execution budget.
	DefaultCommandTimeout = 60 * time.Second
	// DefaultWorkers is the default bounded worker count.
	DefaultWorkers = 8
	// DefaultQueueSize is the default in-memory channel buffer.
	DefaultQueueSize = 512
	// MaxMediaBytes bounds a single inbound media download (20 MiB).
	MaxMediaBytes = 20 << 20
)
