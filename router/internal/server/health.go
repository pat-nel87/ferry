package server

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	"github.com/pat-nel87/ferry/router/internal/embed"
)

// HealthState holds the most recent background probe result for the embedding
// backend. It implements classify.HealthProvider so the classifier can
// short-circuit tier 1 when off-LAN, without ever probing on the request path.
type HealthState struct {
	configured bool
	healthy    atomic.Bool

	mu        sync.Mutex
	lastProbe time.Time
	lastErr   string
}

// NewHealthState starts assuming healthy when an endpoint is configured, so the
// first request before the first probe still attempts tier 1. If the backend is
// down, the first probe (within the interval) flips it.
func NewHealthState(configured bool) *HealthState {
	h := &HealthState{configured: configured}
	h.healthy.Store(configured)
	return h
}

// EmbedHealthy reports the last known backend health.
func (h *HealthState) EmbedHealthy() bool { return h.healthy.Load() }

func (h *HealthState) set(ok bool, errMsg string) {
	h.healthy.Store(ok)
	h.mu.Lock()
	h.lastProbe = time.Now()
	h.lastErr = errMsg
	h.mu.Unlock()
}

// snapshot returns a stable view for the health endpoint.
func (h *HealthState) snapshot() (configured, healthy bool, last time.Time, lastErr string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.configured, h.healthy.Load(), h.lastProbe, h.lastErr
}

// ProbeLoop probes the embedding backend every interval until ctx is done. It is
// the only place the backend is contacted for liveness.
func ProbeLoop(ctx context.Context, client *embed.Client, state *HealthState, interval time.Duration) {
	if !client.Configured() {
		state.set(false, "no embedding endpoint configured")
		return
	}
	// Probe once immediately so health is fresh soon after startup.
	probeOnce(ctx, client, state)
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			probeOnce(ctx, client, state)
		}
	}
}

func probeOnce(ctx context.Context, client *embed.Client, state *HealthState) {
	err := client.Probe(ctx)
	if err != nil {
		state.set(false, err.Error())
		return
	}
	state.set(true, "")
}
