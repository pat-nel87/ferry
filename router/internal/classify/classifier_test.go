package classify

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/pat-nel87/ferry/router/internal/config"
)

type stubEmbed struct {
	configured bool
	vec        []float32
	err        error
	delay      time.Duration
	called     *bool
}

func (s stubEmbed) Configured() bool { return s.configured }

func (s stubEmbed) Embed(ctx context.Context, _ string) ([]float32, error) {
	if s.called != nil {
		*s.called = true
	}
	if s.delay > 0 {
		select {
		case <-time.After(s.delay):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return s.vec, s.err
}

type stubHealth struct{ healthy bool }

func (s stubHealth) EmbedHealthy() bool { return s.healthy }

func newTestClassifier(embed EmbedClient, health HealthProvider, withCentroids bool) *Classifier {
	cfg := config.Default()
	c := NewClassifier(cfg, embed, health)
	if withCentroids {
		c.setCentroids(testCentroids(), "")
	}
	return c
}

// shortCheapReq is a rule-3 candidate ({local, base}).
func shortCheapReq() Request {
	return Request{LastUserMessage: "convert json to yaml", ContextTokensEstimate: 300}
}

func TestRouteTier0Terminal(t *testing.T) {
	called := false
	embed := stubEmbed{configured: true, vec: []float32{1, 0, 0}, called: &called}
	c := newTestClassifier(embed, stubHealth{healthy: true}, true)

	dec := c.Route(context.Background(), Request{ContextTokensEstimate: 25000, LastUserMessage: "big"})
	if dec.Route != config.RoutePremium || dec.DecidedBy != DecidedTier0 {
		t.Fatalf("got route=%s by=%s, want premium/tier0", dec.Route, dec.DecidedBy)
	}
	if called {
		t.Fatalf("embed should not be called for a terminal tier-0 decision")
	}
}

func TestRouteTier1Match(t *testing.T) {
	embed := stubEmbed{configured: true, vec: []float32{0.98, 0.02, 0}}
	c := newTestClassifier(embed, stubHealth{healthy: true}, true)

	dec := c.Route(context.Background(), shortCheapReq())
	if dec.Route != config.RouteLocal || dec.DecidedBy != DecidedTier1 {
		t.Fatalf("got route=%s by=%s reason=%q, want local/tier1", dec.Route, dec.DecidedBy, dec.Reason)
	}
}

func TestRouteEmbedError(t *testing.T) {
	embed := stubEmbed{configured: true, err: errors.New("connection refused")}
	c := newTestClassifier(embed, stubHealth{healthy: true}, true)

	dec := c.Route(context.Background(), shortCheapReq())
	if dec.DecidedBy != DecidedDefault || dec.Route != config.RouteBase {
		t.Fatalf("got route=%s by=%s, want base/default", dec.Route, dec.DecidedBy)
	}
}

func TestRouteEmbedTimeout(t *testing.T) {
	embed := stubEmbed{configured: true, vec: []float32{1, 0, 0}, delay: 100 * time.Millisecond}
	c := newTestClassifier(embed, stubHealth{healthy: true}, true)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	dec := c.Route(ctx, shortCheapReq())
	if dec.DecidedBy != DecidedDefault {
		t.Fatalf("got by=%s, want default on timeout", dec.DecidedBy)
	}
	if dec.Reason != "embedding timeout" {
		t.Fatalf("reason = %q, want embedding timeout", dec.Reason)
	}
}

func TestRouteHealthShortCircuit(t *testing.T) {
	called := false
	embed := stubEmbed{configured: true, vec: []float32{1, 0, 0}, called: &called}
	c := newTestClassifier(embed, stubHealth{healthy: false}, true)

	dec := c.Route(context.Background(), shortCheapReq())
	if dec.DecidedBy != DecidedDefault {
		t.Fatalf("got by=%s, want default when backend unhealthy", dec.DecidedBy)
	}
	if called {
		t.Fatalf("embed must not be called when the backend is unhealthy (off-LAN short-circuit)")
	}
}

func TestRouteNoCentroids(t *testing.T) {
	embed := stubEmbed{configured: true, vec: []float32{1, 0, 0}}
	c := newTestClassifier(embed, stubHealth{healthy: true}, false)

	dec := c.Route(context.Background(), shortCheapReq())
	if dec.DecidedBy != DecidedDefault {
		t.Fatalf("got by=%s, want default with no centroids", dec.DecidedBy)
	}
}

func TestRouteEmbedUnconfigured(t *testing.T) {
	embed := stubEmbed{configured: false}
	c := newTestClassifier(embed, stubHealth{healthy: true}, true)

	dec := c.Route(context.Background(), shortCheapReq())
	if dec.DecidedBy != DecidedDefault {
		t.Fatalf("got by=%s, want default with no embed endpoint", dec.DecidedBy)
	}
}
