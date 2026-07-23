package classify

import (
	"encoding/json"
	"fmt"
	"math"
	"os"

	"github.com/pat-nel87/ferry/router/internal/config"
)

// CentroidsSchemaVersion is the on-disk schema version for centroids.json.
const CentroidsSchemaVersion = 1

// RouteCentroid is one route's averaged, normalized embedding.
type RouteCentroid struct {
	Vector       []float32 `json:"centroid"`
	ExampleCount int       `json:"example_count"`
}

// Centroids is the full centroids.json payload, written by `ferry build`.
type Centroids struct {
	SchemaVersion int                      `json:"schema_version"`
	Model         string                   `json:"embedding_model"`
	Dimension     int                      `json:"dimension"`
	BuildTime     string                   `json:"build_time"`
	Routes        map[string]RouteCentroid `json:"routes"`
}

// LoadCentroids reads and validates a centroids.json file.
func LoadCentroids(path string) (*Centroids, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("load centroids %s: %w", path, err)
	}
	var c Centroids
	if err := json.Unmarshal(data, &c); err != nil {
		return nil, fmt.Errorf("parse centroids %s: %w", path, err)
	}
	if c.SchemaVersion != CentroidsSchemaVersion {
		return nil, fmt.Errorf("centroids schema_version %d, want %d", c.SchemaVersion, CentroidsSchemaVersion)
	}
	if len(c.Routes) == 0 {
		return nil, fmt.Errorf("centroids has no routes")
	}
	for name, rc := range c.Routes {
		if len(rc.Vector) != c.Dimension {
			return nil, fmt.Errorf("route %q centroid dimension %d != declared %d", name, len(rc.Vector), c.Dimension)
		}
	}
	return &c, nil
}

// Save writes centroids to path as pretty JSON.
func (c *Centroids) Save(path string) error {
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal centroids: %w", err)
	}
	return os.WriteFile(path, data, 0o644)
}

// Tier1 scores the query vector against the candidate route centroids and
// applies the threshold-plus-margin decision policy (spec section 5.4).
//
// A confident match requires the best cosine similarity to clear the threshold
// AND to lead the second best by at least the margin. Otherwise the decision
// falls through to the default route with decided_by "default".
func Tier1(query []float32, candidates []string, c *Centroids, cfg config.Tier1Config) Decision {
	type score struct {
		route string
		sim   float64
	}
	var scores []score
	for _, route := range candidates {
		rc, ok := c.Routes[route]
		if !ok {
			continue
		}
		scores = append(scores, score{route: route, sim: cosine(query, rc.Vector)})
	}

	if len(scores) == 0 {
		return Decision{
			Route:     defaultRoute(candidates, cfg.DefaultRoute),
			DecidedBy: DecidedDefault,
			Reason:    "no centroid available for candidate routes",
		}
	}

	// Find best and second best.
	best, second := scores[0], score{sim: -2}
	for _, s := range scores[1:] {
		if s.sim > best.sim {
			second = best
			best = s
		} else if s.sim > second.sim {
			second = s
		}
	}

	margin := best.sim
	if second.sim > -2 {
		margin = best.sim - second.sim
	}

	if best.sim >= cfg.Threshold && (len(scores) == 1 || margin >= cfg.MinMargin) {
		return Decision{
			Route:      best.route,
			Confidence: best.sim,
			DecidedBy:  DecidedTier1,
			Reason: fmt.Sprintf("matched centroid %q (cos %.2f, margin %.2f)",
				best.route, best.sim, margin),
		}
	}

	return Decision{
		Route:      defaultRoute(candidates, cfg.DefaultRoute),
		Confidence: best.sim,
		DecidedBy:  DecidedDefault,
		Reason: fmt.Sprintf("no confident match (best %q cos %.2f, margin %.2f, need cos>=%.2f margin>=%.2f)",
			best.route, best.sim, margin, cfg.Threshold, cfg.MinMargin),
	}
}

// defaultRoute returns preferred if it is in the candidate set, otherwise the
// first candidate. Guarantees the returned route respects the tier-0 restriction.
func defaultRoute(candidates []string, preferred string) string {
	for _, c := range candidates {
		if c == preferred {
			return preferred
		}
	}
	if len(candidates) > 0 {
		return candidates[0]
	}
	return preferred
}

// cosine computes cosine similarity, tolerating non-normalized inputs. Mismatched
// dimensions yield -1 (maximally dissimilar) rather than a panic.
func cosine(a, b []float32) float64 {
	if len(a) != len(b) || len(a) == 0 {
		return -1
	}
	var dot, na, nb float64
	for i := range a {
		av, bv := float64(a[i]), float64(b[i])
		dot += av * bv
		na += av * av
		nb += bv * bv
	}
	if na == 0 || nb == 0 {
		return -1
	}
	return dot / (math.Sqrt(na) * math.Sqrt(nb))
}

// normalize returns a unit-length copy of v. Used at build time so stored
// centroids are unit vectors.
func normalize(v []float32) []float32 {
	var n float64
	for _, x := range v {
		n += float64(x) * float64(x)
	}
	if n == 0 {
		return v
	}
	inv := 1.0 / math.Sqrt(n)
	out := make([]float32, len(v))
	for i, x := range v {
		out[i] = float32(float64(x) * inv)
	}
	return out
}
