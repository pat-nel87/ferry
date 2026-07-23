package classify

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/pat-nel87/ferry/router/internal/config"
)

// EmbedClient is the subset of the embedding client the classifier needs.
// An interface keeps tier-1 testable with a stub and no network.
type EmbedClient interface {
	Configured() bool
	Embed(ctx context.Context, text string) ([]float32, error)
}

// HealthProvider reports the most recent background health of the embedding
// backend. The classifier consults it to short-circuit tier 1 when off-LAN,
// never probing on the request path.
type HealthProvider interface {
	EmbedHealthy() bool
}

// Classifier runs the full two-tier decision. Centroids are swappable at
// runtime so SIGHUP can reload them without downtime.
type Classifier struct {
	cfg    config.Config
	embed  EmbedClient
	health HealthProvider

	mu           sync.RWMutex
	centroids    *Centroids
	centroidNote string // why tier 1 is unavailable, for the health endpoint
}

// NewClassifier builds a classifier. health may be nil, in which case tier 1 is
// never health-short-circuited.
func NewClassifier(cfg config.Config, embed EmbedClient, health HealthProvider) *Classifier {
	return &Classifier{cfg: cfg, embed: embed, health: health, centroidNote: "centroids not loaded"}
}

// ReloadCentroids loads centroids from the configured path and activates them
// only if their embedding model matches the configured one. On any problem it
// deactivates tier 1 (serving tier 0 plus default) and returns the error.
func (c *Classifier) ReloadCentroids() error {
	cent, err := LoadCentroids(c.cfg.CentroidsPath)
	if err != nil {
		c.setCentroids(nil, "load error: "+err.Error())
		return err
	}
	if cent.Model != c.cfg.Embedding.Model {
		note := fmt.Sprintf("model mismatch: centroids built with %q, daemon configured for %q",
			cent.Model, c.cfg.Embedding.Model)
		c.setCentroids(nil, note)
		return errors.New(note)
	}
	c.setCentroids(cent, "")
	return nil
}

func (c *Classifier) setCentroids(cent *Centroids, note string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.centroids = cent
	c.centroidNote = note
}

func (c *Classifier) snapshot() (*Centroids, string) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.centroids, c.centroidNote
}

// Status reports tier-1 readiness for the health endpoint.
func (c *Classifier) Status() (loaded int, buildTime, note string) {
	cent, n := c.snapshot()
	if cent == nil {
		return 0, "", n
	}
	return len(cent.Routes), cent.BuildTime, n
}

// Route produces the routing decision. It honors ctx as the overall deadline;
// if embedding does not return in time, it falls back to the default route.
func (c *Classifier) Route(ctx context.Context, req Request) Decision {
	t0 := Tier0(req, c.cfg.Tier0)
	if t0.Terminal {
		return Decision{
			Route:      t0.Route,
			Confidence: 1.0,
			DecidedBy:  DecidedTier0,
			Reason:     t0.Reason,
		}
	}
	candidates := t0.Candidates

	cent, note := c.snapshot()
	switch {
	case cent == nil:
		return c.fallback(candidates, "tier1 unavailable ("+note+")")
	case !c.embed.Configured():
		return c.fallback(candidates, "tier1 unavailable (no embedding endpoint)")
	case c.health != nil && !c.health.EmbedHealthy():
		// Off-LAN short-circuit: skip the embed call entirely.
		return c.fallback(candidates, "tier1 skipped (embedding backend unhealthy)")
	}

	vec, err := c.embed.Embed(ctx, req.LastUserMessage)
	if err != nil {
		reason := "embedding error: " + err.Error()
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
			reason = "embedding timeout"
		}
		return c.fallback(candidates, reason)
	}

	return Tier1(vec, candidates, cent, c.cfg.Tier1)
}

// fallback builds a default-route decision that respects the tier-0 candidate
// restriction.
func (c *Classifier) fallback(candidates []string, reason string) Decision {
	return Decision{
		Route:     defaultRoute(candidates, c.cfg.Tier1.DefaultRoute),
		DecidedBy: DecidedDefault,
		Reason:    reason,
	}
}
