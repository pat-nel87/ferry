package classify

import (
	"math"
	"testing"

	"github.com/pat-nel87/ferry/router/internal/config"
)

func testCentroids() *Centroids {
	return &Centroids{
		SchemaVersion: CentroidsSchemaVersion,
		Model:         "test-model",
		Dimension:     3,
		Routes: map[string]RouteCentroid{
			config.RouteLocal:   {Vector: []float32{1, 0, 0}, ExampleCount: 8},
			config.RouteBase:    {Vector: []float32{0, 1, 0}, ExampleCount: 8},
			config.RoutePremium: {Vector: []float32{0, 0, 1}, ExampleCount: 8},
		},
	}
}

func TestTier1(t *testing.T) {
	cfg := config.Tier1Config{Threshold: 0.60, MinMargin: 0.08, DefaultRoute: config.RouteBase}
	all := []string{config.RouteLocal, config.RouteBase, config.RoutePremium}
	cent := testCentroids()

	tests := []struct {
		name       string
		query      []float32
		candidates []string
		wantRoute  string
		wantBy     string
	}{
		{
			name:       "confident match to local",
			query:      []float32{0.95, 0.05, 0.0},
			candidates: all,
			wantRoute:  config.RouteLocal,
			wantBy:     DecidedTier1,
		},
		{
			name:       "confident match to premium",
			query:      []float32{0.02, 0.0, 0.99},
			candidates: all,
			wantRoute:  config.RoutePremium,
			wantBy:     DecidedTier1,
		},
		{
			name:       "below threshold falls to default",
			query:      []float32{0.4, 0.4, 0.4},
			candidates: all,
			wantRoute:  config.RouteBase,
			wantBy:     DecidedDefault,
		},
		{
			name:       "tie violates margin, falls to default",
			query:      []float32{0.7, 0.7, 0.0},
			candidates: all,
			wantRoute:  config.RouteBase,
			wantBy:     DecidedDefault,
		},
		{
			name:       "restricted candidates exclude the true nearest",
			query:      []float32{0.0, 0.0, 1.0}, // nearest is premium, but excluded
			candidates: []string{config.RouteLocal, config.RouteBase},
			wantRoute:  config.RouteBase,
			wantBy:     DecidedDefault,
		},
		{
			name:       "restricted candidates match base",
			query:      []float32{0.1, 0.97, 0.0},
			candidates: []string{config.RouteLocal, config.RouteBase},
			wantRoute:  config.RouteBase,
			wantBy:     DecidedTier1,
		},
		{
			name:       "single candidate matches if over threshold regardless of margin",
			query:      []float32{0.9, 0.3, 0.0},
			candidates: []string{config.RouteLocal},
			wantRoute:  config.RouteLocal,
			wantBy:     DecidedTier1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dec := Tier1(tt.query, tt.candidates, cent, cfg)
			if dec.Route != tt.wantRoute {
				t.Fatalf("Route = %q, want %q (reason: %s)", dec.Route, tt.wantRoute, dec.Reason)
			}
			if dec.DecidedBy != tt.wantBy {
				t.Fatalf("DecidedBy = %q, want %q (reason: %s)", dec.DecidedBy, tt.wantBy, dec.Reason)
			}
		})
	}
}

func TestCosine(t *testing.T) {
	cases := []struct {
		a, b []float32
		want float64
	}{
		{[]float32{1, 0}, []float32{1, 0}, 1},
		{[]float32{1, 0}, []float32{0, 1}, 0},
		{[]float32{1, 0}, []float32{-1, 0}, -1},
		{[]float32{2, 0}, []float32{5, 0}, 1},     // magnitude-invariant
		{[]float32{1, 0}, []float32{1, 0, 0}, -1}, // dimension mismatch
		{[]float32{0, 0}, []float32{1, 1}, -1},    // zero vector
	}
	for _, c := range cases {
		got := cosine(c.a, c.b)
		if math.Abs(got-c.want) > 1e-6 {
			t.Errorf("cosine(%v,%v) = %v, want %v", c.a, c.b, got, c.want)
		}
	}
}

func TestNormalize(t *testing.T) {
	v := normalize([]float32{3, 4})
	var n float64
	for _, x := range v {
		n += float64(x) * float64(x)
	}
	if math.Abs(math.Sqrt(n)-1) > 1e-6 {
		t.Errorf("normalized vector length = %v, want 1", math.Sqrt(n))
	}
}
