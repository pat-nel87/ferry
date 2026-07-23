package classify

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/pat-nel87/ferry/router/internal/config"
	"github.com/pat-nel87/ferry/router/internal/embed"
	"gopkg.in/yaml.v3"
)

// goldenFile mirrors testdata/golden.yaml.
type goldenFile struct {
	Floor float64 `yaml:"floor"`
	Cases []struct {
		Prompt string `yaml:"prompt"`
		Expect string `yaml:"expect"`
	} `yaml:"cases"`
}

// TestGoldenLive runs the golden routing set against real centroids built from
// routes.yaml via the live embedding backend. It is skipped unless UNOQ_LIVE=1.
//
// Required env when live:
//
//	UNOQ_LIVE=1
//	FERRY_EMBED_ENDPOINT=http://<board>:8082   (embeddings backend base URL)
//	FERRY_EMBED_MODEL=nomic-embed-text-v1.5     (optional; defaults to config default)
//
// Paths are relative to this package dir, so routes.yaml and testdata/golden.yaml
// resolve to ../../routes.yaml and ../../testdata/golden.yaml.
func TestGoldenLive(t *testing.T) {
	if os.Getenv("UNOQ_LIVE") != "1" {
		t.Skip("set UNOQ_LIVE=1 (and FERRY_EMBED_ENDPOINT) to run the live golden test")
	}
	endpoint := os.Getenv("FERRY_EMBED_ENDPOINT")
	if endpoint == "" {
		t.Fatal("UNOQ_LIVE=1 but FERRY_EMBED_ENDPOINT is unset")
	}
	model := os.Getenv("FERRY_EMBED_MODEL")
	if model == "" {
		model = config.Default().Embedding.Model
	}

	client := embed.New(endpoint, model, 30*time.Second)
	ctx := context.Background()

	rf, err := LoadRoutesFile("../../routes.yaml")
	if err != nil {
		t.Fatal(err)
	}
	vecs, err := EmbedRoutes(ctx, rf, client.Embed)
	if err != nil {
		t.Fatalf("embed routes: %v", err)
	}
	cent, err := BuildCentroids(vecs, model, "test")
	if err != nil {
		t.Fatal(err)
	}

	var gf goldenFile
	data, err := os.ReadFile("../../testdata/golden.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if err := yaml.Unmarshal(data, &gf); err != nil {
		t.Fatal(err)
	}

	cfg := config.Default()
	cfg.Embedding.Endpoint = endpoint
	cfg.Embedding.Model = model
	clf := NewClassifier(cfg, client, stubHealth{healthy: true})
	clf.setCentroids(cent, "")

	correct := 0
	for _, c := range gf.Cases {
		dec := clf.Route(ctx, Request{LastUserMessage: c.Prompt, ContextTokensEstimate: 500})
		if dec.Route == c.Expect {
			correct++
		} else {
			t.Logf("MISS %q -> %s (want %s) [%s: %s]", c.Prompt, dec.Route, c.Expect, dec.DecidedBy, dec.Reason)
		}
	}
	acc := float64(correct) / float64(len(gf.Cases))
	t.Logf("golden accuracy: %.1f%% (%d/%d), floor %.1f%%", acc*100, correct, len(gf.Cases), gf.Floor*100)
	if acc < gf.Floor {
		t.Fatalf("golden accuracy %.1f%% below floor %.1f%%", acc*100, gf.Floor*100)
	}
}
