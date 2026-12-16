package observability

import (
	"sync"
	"sync/atomic"
)

// Metrics is a minimal, allocation-light counter set for key runtime events.
// It is intentionally simple (no external metrics backend) to suit Railway's
// resource constraints.
type Metrics struct {
	enqueued   atomic.Int64
	processed  atomic.Int64
	failed     atomic.Int64
	recovered  atomic.Int64
	sent       atomic.Int64
	sendFailed atomic.Int64

	mu     sync.RWMutex
	gauges map[string]int64
}

// NewMetrics creates an empty Metrics.
func NewMetrics() *Metrics {
	return &Metrics{gauges: make(map[string]int64)}
}

func (m *Metrics) IncEnqueued()   { m.enqueued.Add(1) }
func (m *Metrics) IncProcessed()  { m.processed.Add(1) }
func (m *Metrics) IncFailed()     { m.failed.Add(1) }
func (m *Metrics) IncRecovered()  { m.recovered.Add(1) }
func (m *Metrics) IncSent()       { m.sent.Add(1) }
func (m *Metrics) IncSendFailed() { m.sendFailed.Add(1) }

// SetGauge records a named gauge value (e.g. queue depth).
func (m *Metrics) SetGauge(name string, v int64) {
	m.mu.Lock()
	m.gauges[name] = v
	m.mu.Unlock()
}

// Snapshot returns a copy of all counters and gauges.
func (m *Metrics) Snapshot() map[string]int64 {
	out := map[string]int64{
		"enqueued":    m.enqueued.Load(),
		"processed":   m.processed.Load(),
		"failed":      m.failed.Load(),
		"recovered":   m.recovered.Load(),
		"sent":        m.sent.Load(),
		"send_failed": m.sendFailed.Load(),
	}
	m.mu.RLock()
	for k, v := range m.gauges {
		out[k] = v
	}
	m.mu.RUnlock()
	return out
}
