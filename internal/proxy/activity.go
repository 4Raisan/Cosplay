package proxy

import (
	"sync"
	"sync/atomic"
	"time"
)

type ActivityEntry struct {
	ID             int64  `json:"id"`
	Timestamp      string `json:"timestamp"`
	Endpoint       string `json:"endpoint"`
	RequestedModel string `json:"requested_model"`
	ProviderName   string `json:"provider_name"`
	UpstreamModel  string `json:"upstream_model"`
	StatusCode     int    `json:"status_code"`
	LatencyMs      int64  `json:"latency_ms"`
	Stream         bool   `json:"stream"`
	Error          string `json:"error,omitempty"`
}

// ActivityBuffer stores recent proxy request telemetry in a fixed-capacity ring buffer.
type ActivityBuffer struct {
	mu          sync.RWMutex
	entries     []ActivityEntry
	capacity    int
	nextID      atomic.Int64
	totalReqs   atomic.Int64
	errorReqs   atomic.Int64
}

func NewActivityBuffer(capacity int) *ActivityBuffer {
	if capacity <= 0 {
		capacity = 100
	}
	return &ActivityBuffer{
		entries:  make([]ActivityEntry, 0, capacity),
		capacity: capacity,
	}
}

func (ab *ActivityBuffer) Record(entry ActivityEntry) {
	ab.totalReqs.Add(1)
	if entry.StatusCode >= 400 || entry.Error != "" {
		ab.errorReqs.Add(1)
	}
	entry.ID = ab.nextID.Add(1)
	if entry.Timestamp == "" {
		entry.Timestamp = time.Now().UTC().Format(time.RFC3339)
	}

	ab.mu.Lock()
	defer ab.mu.Unlock()
	if len(ab.entries) >= ab.capacity {
		copy(ab.entries, ab.entries[1:])
		ab.entries[len(ab.entries)-1] = entry
	} else {
		ab.entries = append(ab.entries, entry)
	}
}

func (ab *ActivityBuffer) Snapshot() (entries []ActivityEntry, total int64, errors int64) {
	ab.mu.RLock()
	defer ab.mu.RUnlock()
	out := make([]ActivityEntry, len(ab.entries))
	// Return newest first
	for i, e := range ab.entries {
		out[len(ab.entries)-1-i] = e
	}
	return out, ab.totalReqs.Load(), ab.errorReqs.Load()
}

func (ab *ActivityBuffer) Reset() {
	ab.mu.Lock()
	defer ab.mu.Unlock()
	ab.entries = ab.entries[:0]
	ab.totalReqs.Store(0)
	ab.errorReqs.Store(0)
}
