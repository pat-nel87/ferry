package server

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/pat-nel87/ferry/router/internal/classify"
	"github.com/pat-nel87/ferry/router/internal/config"
	"github.com/pat-nel87/ferry/router/internal/embed"
	"github.com/pat-nel87/ferry/router/internal/telemetry"
)

func buildTestServer(t *testing.T, endpoint, model, centroidsPath string, healthy bool) *Server {
	t.Helper()
	cfg := config.Default()
	cfg.Embedding.Endpoint = endpoint
	cfg.Embedding.Model = model
	cfg.CentroidsPath = centroidsPath
	cfg.Telemetry.LogPath = filepath.Join(t.TempDir(), "decisions.jsonl")

	embedClient := embed.New(endpoint, model, 200*time.Millisecond)
	health := NewHealthState(embedClient.Configured())
	health.healthy.Store(healthy)
	clf := classify.NewClassifier(cfg, embedClient, health)
	if centroidsPath != "" {
		if err := clf.ReloadCentroids(); err != nil {
			t.Fatalf("ReloadCentroids: %v", err)
		}
	}
	logger, err := telemetry.NewLogger(cfg.Telemetry.LogPath, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(logger.Close)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	return New(cfg, clf, logger, health, log)
}

func postRoute(t *testing.T, h http.Handler, body string) routeResponse {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/v1/route", bytes.NewBufferString(body))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("route status = %d, body %s", rec.Code, rec.Body.String())
	}
	var resp routeResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode route response: %v (%s)", err, rec.Body.String())
	}
	return resp
}

// Board deliberately down: no embedding endpoint, no centroids. Every request
// must still return 200 within deadline via tier 0 or the default route.
func TestRouteBoardDown(t *testing.T) {
	srv := buildTestServer(t, "", "test-model", "", false)
	h := srv.Handler()

	// Rule 2: large context short-circuits to premium via tier 0, no embed needed.
	resp := postRoute(t, h, `{"schema_version":1,"last_user_message":"x","context_tokens_estimate":25000}`)
	if resp.Route != config.RoutePremium || resp.DecidedBy != classify.DecidedTier0 {
		t.Fatalf("large context: got %s/%s, want premium/tier0", resp.Route, resp.DecidedBy)
	}

	// Rule 3 candidate but no centroids: falls to default base.
	resp = postRoute(t, h, `{"schema_version":1,"last_user_message":"convert json to yaml","context_tokens_estimate":300}`)
	if resp.Route != config.RouteBase || resp.DecidedBy != classify.DecidedDefault {
		t.Fatalf("short query board down: got %s/%s, want base/default", resp.Route, resp.DecidedBy)
	}

	// Tools present: never local; with no centroids, default base.
	resp = postRoute(t, h, `{"schema_version":1,"last_user_message":"do a thing","has_tools":true,"context_tokens_estimate":500}`)
	if resp.Route == config.RouteLocal {
		t.Fatalf("tool request routed local, must never happen")
	}
}

// Board up: stub embeddings server plus matching centroids exercises tier 1.
func TestRouteBoardUpTier1(t *testing.T) {
	embedSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		// Return a vector aligned with the "local" centroid below.
		w.Write([]byte(`{"data":[{"embedding":[1,0,0]}]}`))
	}))
	defer embedSrv.Close()

	centPath := filepath.Join(t.TempDir(), "centroids.json")
	cent, err := classify.BuildCentroids(map[string][][]float32{
		config.RouteLocal:   {{1, 0, 0}},
		config.RouteBase:    {{0, 1, 0}},
		config.RoutePremium: {{0, 0, 1}},
	}, "test-model", "2026-07-23T00:00:00.000Z")
	if err != nil {
		t.Fatal(err)
	}
	if err := cent.Save(centPath); err != nil {
		t.Fatal(err)
	}

	srv := buildTestServer(t, embedSrv.URL, "test-model", centPath, true)
	h := srv.Handler()

	// Rule 3 candidate {local, base}; embedding aligns with local -> tier1 local.
	resp := postRoute(t, h, `{"schema_version":1,"last_user_message":"convert json to yaml","context_tokens_estimate":300}`)
	if resp.Route != config.RouteLocal || resp.DecidedBy != classify.DecidedTier1 {
		t.Fatalf("board up: got %s/%s reason=%q, want local/tier1", resp.Route, resp.DecidedBy, resp.Reason)
	}
}

func TestHealthEndpoint(t *testing.T) {
	srv := buildTestServer(t, "", "test-model", "", false)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/health", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("health status = %d", rec.Code)
	}
	var resp healthResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Status != "ok" {
		t.Fatalf("status = %q, want ok", resp.Status)
	}
	if resp.EmbedBackend != "unconfigured" {
		t.Fatalf("embed_backend = %q, want unconfigured", resp.EmbedBackend)
	}
	if resp.CentroidsLoaded != 0 {
		t.Fatalf("centroids_loaded = %d, want 0", resp.CentroidsLoaded)
	}
}

func TestDecisionsEndpoint(t *testing.T) {
	srv := buildTestServer(t, "", "test-model", "", false)
	rec := httptest.NewRecorder()
	body := `{"request_id":"abc","dispatch":"copilot:base","ttft_ms":100,"total_ms":900,"completion_chars":50}`
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/decisions", bytes.NewBufferString(body)))
	if rec.Code != http.StatusAccepted {
		t.Fatalf("decisions status = %d, want 202", rec.Code)
	}
}

func TestRouteBadJSON(t *testing.T) {
	srv := buildTestServer(t, "", "test-model", "", false)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/route", bytes.NewBufferString(`{bad`)))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("bad json status = %d, want 400", rec.Code)
	}
}
