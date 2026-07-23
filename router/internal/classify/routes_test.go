package classify

import (
	"context"
	"testing"

	"github.com/pat-nel87/ferry/router/internal/config"
)

// syntheticVecs builds well-separated clusters, one per route.
func syntheticVecs() map[string][][]float32 {
	return map[string][][]float32{
		config.RouteLocal: {
			{1.0, 0.0, 0.0}, {0.95, 0.05, 0.0}, {0.9, 0.1, 0.05}, {0.98, 0.0, 0.02},
		},
		config.RouteBase: {
			{0.0, 1.0, 0.0}, {0.05, 0.95, 0.0}, {0.1, 0.9, 0.05}, {0.0, 0.98, 0.02},
		},
		config.RoutePremium: {
			{0.0, 0.0, 1.0}, {0.0, 0.05, 0.95}, {0.05, 0.1, 0.9}, {0.02, 0.0, 0.98},
		},
	}
}

func TestValidateSeparableClusters(t *testing.T) {
	m := Validate(syntheticVecs(), ValidateConfig{})
	if m.Total != 12 {
		t.Fatalf("Total = %d, want 12", m.Total)
	}
	if acc := m.Accuracy(); acc < 0.99 {
		t.Fatalf("accuracy = %.2f, want ~1.0 for separable clusters\n%s", acc, FormatConfusion(m))
	}
}

func TestBuildCentroids(t *testing.T) {
	cent, err := BuildCentroids(syntheticVecs(), "test-model", "2026-07-23T00:00:00.000Z")
	if err != nil {
		t.Fatal(err)
	}
	if cent.Dimension != 3 {
		t.Fatalf("Dimension = %d, want 3", cent.Dimension)
	}
	if len(cent.Routes) != 3 {
		t.Fatalf("routes = %d, want 3", len(cent.Routes))
	}
	// Each centroid must be a unit vector.
	for name, rc := range cent.Routes {
		var n float64
		for _, x := range rc.Vector {
			n += float64(x) * float64(x)
		}
		if n < 0.99 || n > 1.01 {
			t.Errorf("route %q centroid not unit length (norm^2=%.4f)", name, n)
		}
		if rc.ExampleCount != 4 {
			t.Errorf("route %q example count = %d, want 4", name, rc.ExampleCount)
		}
	}
}

func TestEmbedRoutes(t *testing.T) {
	rf := &RoutesFile{
		Routes: []RouteDef{
			{Name: "local", Examples: []string{"a", "b"}},
			{Name: "base", Examples: []string{"c"}},
		},
	}
	embed := func(_ context.Context, text string) ([]float32, error) {
		return []float32{float32(len(text)), 0}, nil
	}
	vecs, err := EmbedRoutes(context.Background(), rf, embed)
	if err != nil {
		t.Fatal(err)
	}
	if len(vecs["local"]) != 2 || len(vecs["base"]) != 1 {
		t.Fatalf("got local=%d base=%d, want 2 and 1", len(vecs["local"]), len(vecs["base"]))
	}
}
