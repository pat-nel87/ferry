// Package config loads and validates the router daemon configuration. Every
// routing threshold lives here, never hard-coded in the classifier, so tuning
// is a config edit and a SIGHUP away.
package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

// Valid route names. These are the literal wire values; presentation-layer
// vocabulary (obol, crossing) never appears here.
const (
	RouteLocal   = "local"
	RouteBase    = "base"
	RoutePremium = "premium"
)

func validRoute(r string) bool {
	switch r {
	case RouteLocal, RouteBase, RoutePremium:
		return true
	}
	return false
}

// Config is the full daemon configuration.
type Config struct {
	// Listen is the TCP address the HTTP server binds. Localhost only in v1.
	Listen string `yaml:"listen"`
	// DecisionDeadlineMS bounds the whole /v1/route handler. If tier 1 has not
	// resolved by then, the daemon answers with the tier-0 result or the default.
	DecisionDeadlineMS int `yaml:"decision_deadline_ms"`
	// CentroidsPath points at the centroids.json produced by `ferry build`.
	CentroidsPath string `yaml:"centroids_path"`

	Embedding EmbeddingConfig `yaml:"embedding"`
	Tier0     Tier0Config     `yaml:"tier0"`
	Tier1     Tier1Config     `yaml:"tier1"`
	Telemetry TelemetryConfig `yaml:"telemetry"`
}

// EmbeddingConfig describes the embedding backend. It is a plain
// OpenAI-compatible endpoint; no board-specific assumptions live in code.
type EmbeddingConfig struct {
	// Endpoint is the base URL of the embeddings server, for example
	// http://uno-q.local:8082. The daemon appends /v1/embeddings.
	Endpoint string `yaml:"endpoint"`
	// Model is the embedding model name sent to the backend. Must match the
	// model recorded in centroids.json or tier 1 is disabled.
	Model string `yaml:"model"`
	// TimeoutMS is the per-request client timeout for an embedding call.
	TimeoutMS int `yaml:"timeout_ms"`
	// HealthProbeIntervalS is how often the daemon probes the backend in the
	// background. Never probed on the request path.
	HealthProbeIntervalS int `yaml:"health_probe_interval_s"`
}

// Tier0Config holds the deterministic-rule thresholds (spec section 5.3).
type Tier0Config struct {
	// ContextLargeTokens: above this, route premium outright (rule 2).
	ContextLargeTokens int `yaml:"context_large_tokens"`
	// ShortMessageChars: message shorter than this is a local candidate (rule 3).
	ShortMessageChars int `yaml:"short_message_chars"`
	// SmallContextTokens: context below this is a local candidate (rule 3).
	SmallContextTokens int `yaml:"small_context_tokens"`
}

// Tier1Config holds the centroid-matching decision policy (spec section 5.4).
type Tier1Config struct {
	// Threshold is the minimum cosine similarity for a confident match.
	Threshold float64 `yaml:"threshold"`
	// MinMargin is the minimum gap between best and second-best similarity.
	MinMargin float64 `yaml:"min_margin"`
	// DefaultRoute is used when tier 1 does not produce a confident match.
	DefaultRoute string `yaml:"default_route"`
}

// TelemetryConfig controls the JSONL decision log.
type TelemetryConfig struct {
	// LogPath is where decision events are appended.
	LogPath string `yaml:"log_path"`
	// PendingTTLS is how long the daemon holds a half-record awaiting the
	// extension's completion post before flushing it with null outcome fields.
	PendingTTLS int `yaml:"pending_ttl_s"`
}

// Default returns a Config populated with the spec's initial values. Loading a
// file overlays only the fields present in that file.
func Default() Config {
	return Config{
		Listen:             "127.0.0.1:7893",
		DecisionDeadlineMS: 250,
		CentroidsPath:      "centroids.json",
		Embedding: EmbeddingConfig{
			Endpoint:             "",
			Model:                "nomic-embed-text-v1.5",
			TimeoutMS:            200,
			HealthProbeIntervalS: 30,
		},
		Tier0: Tier0Config{
			ContextLargeTokens: 20000,
			ShortMessageChars:  200,
			SmallContextTokens: 2000,
		},
		Tier1: Tier1Config{
			Threshold:    0.60,
			MinMargin:    0.08,
			DefaultRoute: RouteBase,
		},
		Telemetry: TelemetryConfig{
			LogPath:     "~/.local/share/ferry/decisions.jsonl",
			PendingTTLS: 300,
		},
	}
}

// Load reads a YAML config file, overlaying it on Default, then validates.
// A missing path returns Default with no error so the daemon can run with only
// the built-in values plus an endpoint supplied elsewhere.
func Load(path string) (Config, error) {
	cfg := Default()
	if path == "" {
		return cfg, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return cfg, nil
		}
		return cfg, fmt.Errorf("read config %s: %w", path, err)
	}
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return cfg, fmt.Errorf("parse config %s: %w", path, err)
	}
	if err := cfg.normalizeAndValidate(); err != nil {
		return cfg, err
	}
	return cfg, nil
}

func (c *Config) normalizeAndValidate() error {
	c.CentroidsPath = expandHome(c.CentroidsPath)
	c.Telemetry.LogPath = expandHome(c.Telemetry.LogPath)
	c.Embedding.Endpoint = strings.TrimRight(c.Embedding.Endpoint, "/")

	if c.Listen == "" {
		return fmt.Errorf("listen must not be empty")
	}
	if c.DecisionDeadlineMS <= 0 {
		return fmt.Errorf("decision_deadline_ms must be positive")
	}
	if c.Embedding.TimeoutMS <= 0 {
		return fmt.Errorf("embedding.timeout_ms must be positive")
	}
	if c.Embedding.HealthProbeIntervalS <= 0 {
		return fmt.Errorf("embedding.health_probe_interval_s must be positive")
	}
	if !validRoute(c.Tier1.DefaultRoute) {
		return fmt.Errorf("tier1.default_route %q is not one of local/base/premium", c.Tier1.DefaultRoute)
	}
	if c.Tier1.Threshold < 0 || c.Tier1.Threshold > 1 {
		return fmt.Errorf("tier1.threshold must be in [0,1], got %v", c.Tier1.Threshold)
	}
	if c.Tier1.MinMargin < 0 || c.Tier1.MinMargin > 1 {
		return fmt.Errorf("tier1.min_margin must be in [0,1], got %v", c.Tier1.MinMargin)
	}
	return nil
}

// expandHome resolves a leading ~ to the user's home directory.
func expandHome(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") {
		home, err := os.UserHomeDir()
		if err == nil {
			if p == "~" {
				return home
			}
			return filepath.Join(home, p[2:])
		}
	}
	return p
}
