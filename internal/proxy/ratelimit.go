package proxy

import (
	"fmt"
	"sync"
	"time"
)

// RateLimiter enforces per-provider sliding-window request limits.
type RateLimiter struct {
	mu      sync.Mutex
	history map[string][]time.Time
}

func NewRateLimiter() *RateLimiter {
	return &RateLimiter{
		history: make(map[string][]time.Time),
	}
}

func (rl *RateLimiter) Check(providerID string, maxRequests, windowSeconds int) *ProxyError {
	if maxRequests <= 0 || windowSeconds <= 0 {
		return nil
	}
	now := time.Now()
	cutoff := now.Add(-time.Duration(windowSeconds) * time.Second)

	rl.mu.Lock()
	defer rl.mu.Unlock()

	list := rl.history[providerID]
	kept := list[:0]
	for _, ts := range list {
		if ts.After(cutoff) {
			kept = append(kept, ts)
		}
	}
	if len(kept) >= maxRequests {
		rl.history[providerID] = kept
		return NewRateLimitError(fmt.Sprintf(
			"Rate limit exceeded for provider %s (%d requests per %ds).",
			providerID, maxRequests, windowSeconds,
		))
	}
	kept = append(kept, now)
	rl.history[providerID] = kept
	return nil
}

func (rl *RateLimiter) Prune(providerID string) {
	rl.mu.Lock()
	defer rl.mu.Unlock()
	delete(rl.history, providerID)
}

func (rl *RateLimiter) Reset() {
	rl.mu.Lock()
	defer rl.mu.Unlock()
	rl.history = make(map[string][]time.Time)
}
