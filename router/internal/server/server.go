package server

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"time"
	"unicode/utf8"

	"github.com/pat-nel87/ferry/router/internal/classify"
	"github.com/pat-nel87/ferry/router/internal/config"
	"github.com/pat-nel87/ferry/router/internal/telemetry"
)

// maxMessageChars bounds the last_user_message the daemon will process, matching
// the client-side truncation in the privacy posture (spec section 5.2).
const maxMessageChars = 2000

// Server wires the HTTP handlers to the classifier, telemetry, and health state.
type Server struct {
	cfg    config.Config
	clf    *classify.Classifier
	logger *telemetry.Logger
	health *HealthState
	log    *slog.Logger
}

// New builds a Server.
func New(cfg config.Config, clf *classify.Classifier, logger *telemetry.Logger, health *HealthState, log *slog.Logger) *Server {
	return &Server{cfg: cfg, clf: clf, logger: logger, health: health, log: log}
}

// Handler returns the daemon's HTTP mux. Handlers are registered through a chain
// so auth middleware can be inserted later without touching the handlers.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/route", s.handleRoute)
	mux.HandleFunc("POST /v1/decisions", s.handleDecisions)
	mux.HandleFunc("GET /v1/health", s.handleHealth)
	return chain(mux)
}

// chain is the middleware insertion point; identity for now.
func chain(h http.Handler) http.Handler {
	return h
}

type routeRequest struct {
	SchemaVersion         int      `json:"schema_version"`
	RequestID             string   `json:"request_id"`
	LastUserMessage       string   `json:"last_user_message"`
	ContextTokensEstimate int      `json:"context_tokens_estimate"`
	MessageCount          int      `json:"message_count"`
	HasTools              bool     `json:"has_tools"`
	IsAgentContinuation   bool     `json:"is_agent_continuation"`
	LanguageHints         []string `json:"language_hints"`
	Client                string   `json:"client"`
}

type routeResponse struct {
	SchemaVersion int     `json:"schema_version"`
	Route         string  `json:"route"`
	Confidence    float64 `json:"confidence"`
	DecidedBy     string  `json:"decided_by"`
	Reason        string  `json:"reason"`
	LatencyMS     int     `json:"latency_ms"`
}

func (s *Server) handleRoute(w http.ResponseWriter, r *http.Request) {
	var req routeRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		// Malformed client input, not a daemon fault. 400, never 5xx.
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return
	}

	msg := truncateRunes(req.LastUserMessage, maxMessageChars)
	creq := classify.Request{
		LastUserMessage:       msg,
		ContextTokensEstimate: req.ContextTokensEstimate,
		MessageCount:          req.MessageCount,
		HasTools:              req.HasTools,
		IsAgentContinuation:   req.IsAgentContinuation,
		LanguageHints:         req.LanguageHints,
	}

	ctx, cancel := context.WithTimeout(r.Context(), time.Duration(s.cfg.DecisionDeadlineMS)*time.Millisecond)
	defer cancel()

	start := time.Now()
	dec := s.clf.Route(ctx, creq)
	latencyMS := int(time.Since(start).Milliseconds())

	// Record the daemon's half of the decision for telemetry correlation.
	s.logger.RecordDecision(telemetry.Event{
		TS:                    telemetry.Now(),
		RequestID:             req.RequestID,
		Route:                 dec.Route,
		DecidedBy:             dec.DecidedBy,
		Confidence:            dec.Confidence,
		RouteLatencyMS:        latencyMS,
		ContextTokensEstimate: req.ContextTokensEstimate,
	})

	writeJSON(w, http.StatusOK, routeResponse{
		SchemaVersion: 1,
		Route:         dec.Route,
		Confidence:    dec.Confidence,
		DecidedBy:     dec.DecidedBy,
		Reason:        dec.Reason,
		LatencyMS:     latencyMS,
	})
}

func (s *Server) handleDecisions(w http.ResponseWriter, r *http.Request) {
	var c telemetry.Completion
	if err := json.NewDecoder(r.Body).Decode(&c); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid decision body"})
		return
	}
	s.logger.CompleteDecision(c)
	// Fire-and-forget: acknowledge immediately, append asynchronously.
	w.WriteHeader(http.StatusAccepted)
}

type healthResponse struct {
	Status            string `json:"status"`
	EmbedBackend      string `json:"embed_backend"`
	CentroidsLoaded   int    `json:"centroids_loaded"`
	CentroidBuildTime string `json:"centroid_build_time"`
	Note              string `json:"note,omitempty"`
}

func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	loaded, buildTime, note := s.clf.Status()

	configured, healthy, _, lastErr := s.health.snapshot()
	embedStatus := "ok"
	switch {
	case !configured:
		embedStatus = "unconfigured"
	case !healthy:
		embedStatus = "down"
	}

	// Surface a degraded centroid note or the last probe error.
	if note == "" && !healthy && lastErr != "" {
		note = "embed backend: " + lastErr
	}

	writeJSON(w, http.StatusOK, healthResponse{
		Status:            "ok",
		EmbedBackend:      embedStatus,
		CentroidsLoaded:   loaded,
		CentroidBuildTime: buildTime,
		Note:              note,
	})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func truncateRunes(s string, max int) string {
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	runes := []rune(s)
	return string(runes[:max])
}
