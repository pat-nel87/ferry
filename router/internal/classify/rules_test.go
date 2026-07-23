package classify

import (
	"reflect"
	"testing"

	"github.com/pat-nel87/ferry/router/internal/config"
)

func TestTier0(t *testing.T) {
	cfg := config.Default().Tier0

	tests := []struct {
		name         string
		req          Request
		wantTerminal bool
		wantRoute    string
		wantCands    []string
	}{
		{
			name:         "rule2 large context short circuits to premium",
			req:          Request{ContextTokensEstimate: 20001, LastUserMessage: "x"},
			wantTerminal: true,
			wantRoute:    config.RoutePremium,
		},
		{
			name:      "rule1 tools exclude local",
			req:       Request{HasTools: true, LastUserMessage: "short", ContextTokensEstimate: 100},
			wantCands: []string{config.RouteBase, config.RoutePremium},
		},
		{
			name:      "rule1 agent continuation excludes local",
			req:       Request{IsAgentContinuation: true, LastUserMessage: "a much longer message here", ContextTokensEstimate: 5000},
			wantCands: []string{config.RouteBase, config.RoutePremium},
		},
		{
			name:      "rule3 short cheap query restricts to local and base",
			req:       Request{LastUserMessage: "convert json to yaml", ContextTokensEstimate: 500},
			wantCands: []string{config.RouteLocal, config.RouteBase},
		},
		{
			name:      "rule1 and rule3 compose to base only",
			req:       Request{IsAgentContinuation: true, LastUserMessage: "short", ContextTokensEstimate: 500},
			wantCands: []string{config.RouteBase},
		},
		{
			name:      "rule4 no restriction leaves all routes",
			req:       Request{LastUserMessage: longString(500), ContextTokensEstimate: 5000},
			wantCands: []string{config.RouteLocal, config.RouteBase, config.RoutePremium},
		},
		{
			name:         "rule1 with large context still premium terminal",
			req:          Request{HasTools: true, ContextTokensEstimate: 30000, LastUserMessage: "x"},
			wantTerminal: true,
			wantRoute:    config.RoutePremium,
		},
		{
			name:      "long message with small context is not a local candidate",
			req:       Request{LastUserMessage: longString(250), ContextTokensEstimate: 500},
			wantCands: []string{config.RouteLocal, config.RouteBase, config.RoutePremium},
		},
		{
			name:      "short message with large-ish context is not a local candidate",
			req:       Request{LastUserMessage: "short", ContextTokensEstimate: 5000},
			wantCands: []string{config.RouteLocal, config.RouteBase, config.RoutePremium},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Tier0(tt.req, cfg)
			if got.Terminal != tt.wantTerminal {
				t.Fatalf("Terminal = %v, want %v (reason: %s)", got.Terminal, tt.wantTerminal, got.Reason)
			}
			if tt.wantTerminal {
				if got.Route != tt.wantRoute {
					t.Fatalf("Route = %q, want %q", got.Route, tt.wantRoute)
				}
				return
			}
			if !reflect.DeepEqual(got.Candidates, tt.wantCands) {
				t.Fatalf("Candidates = %v, want %v", got.Candidates, tt.wantCands)
			}
		})
	}
}

func longString(n int) string {
	b := make([]byte, n)
	for i := range b {
		b[i] = 'a'
	}
	return string(b)
}
