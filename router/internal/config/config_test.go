package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDefaultIsValid(t *testing.T) {
	c := Default()
	if err := c.normalizeAndValidate(); err != nil {
		t.Fatalf("default config invalid: %v", err)
	}
	if c.Listen != "127.0.0.1:7893" {
		t.Fatalf("listen = %q", c.Listen)
	}
	if c.Tier1.DefaultRoute != RouteBase {
		t.Fatalf("default route = %q, want base", c.Tier1.DefaultRoute)
	}
}

func TestLoadEmptyPathReturnsDefault(t *testing.T) {
	c, err := Load("")
	if err != nil {
		t.Fatal(err)
	}
	if c.DecisionDeadlineMS != 250 {
		t.Fatalf("deadline = %d, want 250", c.DecisionDeadlineMS)
	}
}

func TestLoadOverlay(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	yaml := `
listen: "127.0.0.1:9000"
embedding:
  endpoint: "http://board.local:8082/"
  model: "custom-model"
tier1:
  threshold: 0.75
  default_route: "premium"
`
	if err := os.WriteFile(path, []byte(yaml), 0o644); err != nil {
		t.Fatal(err)
	}
	c, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if c.Listen != "127.0.0.1:9000" {
		t.Fatalf("listen = %q", c.Listen)
	}
	// Trailing slash trimmed during normalize.
	if c.Embedding.Endpoint != "http://board.local:8082" {
		t.Fatalf("endpoint = %q", c.Embedding.Endpoint)
	}
	if c.Tier1.Threshold != 0.75 || c.Tier1.DefaultRoute != RoutePremium {
		t.Fatalf("tier1 overlay wrong: %+v", c.Tier1)
	}
	// Unset fields keep defaults.
	if c.DecisionDeadlineMS != 250 {
		t.Fatalf("deadline = %d, want default 250", c.DecisionDeadlineMS)
	}
}

func TestLoadInvalidRoute(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte("tier1:\n  default_route: bogus\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil {
		t.Fatal("expected error for invalid default_route")
	}
}

func TestLoadMissingFileReturnsDefault(t *testing.T) {
	c, err := Load(filepath.Join(t.TempDir(), "nope.yaml"))
	if err != nil {
		t.Fatalf("missing file should not error: %v", err)
	}
	if c.Listen == "" {
		t.Fatal("expected default listen")
	}
}
