package classify

import (
	"fmt"
	"sort"
	"unicode/utf8"

	"github.com/pat-nel87/ferry/router/internal/config"
)

// canonicalRoutes is the full route set, in a fixed order for deterministic
// candidate lists.
var canonicalRoutes = []string{config.RouteLocal, config.RouteBase, config.RoutePremium}

// Tier0Outcome is what the deterministic rules produce: either a terminal route
// or a restricted candidate set to hand to tier 1.
type Tier0Outcome struct {
	// Terminal is true when a rule decided the route outright (only rule 2).
	Terminal bool
	// Route is set when Terminal is true.
	Route string
	// Candidates is the restricted set for tier 1 when Terminal is false.
	Candidates []string
	// Reason is a human-readable trace of which rules fired.
	Reason string
}

// Tier0 evaluates the deterministic rules in order (spec section 5.3).
//
// Rules 1 and 3 restrict the candidate set and continue; only rule 2 is
// terminal. Restrictions compose by intersection, so a cheap-looking agent
// continuation (rule 1 excludes local, rule 3 excludes premium) resolves to
// base without a special case.
func Tier0(req Request, cfg config.Tier0Config) Tier0Outcome {
	candidates := map[string]bool{
		config.RouteLocal:   true,
		config.RouteBase:    true,
		config.RoutePremium: true,
	}
	var reasons []string

	// Rule 1: tool-bearing or mid tool-loop requests never route local.
	if req.HasTools || req.IsAgentContinuation {
		intersect(candidates, config.RouteBase, config.RoutePremium)
		reasons = append(reasons, "rule1 excluded local (tools or agent continuation)")
	}

	// Rule 2: large context is synthesis work; route premium outright.
	if req.ContextTokensEstimate > cfg.ContextLargeTokens {
		return Tier0Outcome{
			Terminal: true,
			Route:    config.RoutePremium,
			Reason: fmt.Sprintf("rule2 large context (%d > %d tokens)",
				req.ContextTokensEstimate, cfg.ContextLargeTokens),
		}
	}

	// Rule 3: short message with small context is a local candidate, but confirm
	// with the embedding by restricting to {local, base} rather than deciding.
	msgLen := utf8.RuneCountInString(req.LastUserMessage)
	if msgLen < cfg.ShortMessageChars && req.ContextTokensEstimate < cfg.SmallContextTokens && !req.HasTools {
		intersect(candidates, config.RouteLocal, config.RouteBase)
		reasons = append(reasons, "rule3 short cheap query (local candidate)")
	}

	out := Tier0Outcome{
		Terminal:   false,
		Candidates: canonicalize(candidates),
		Reason:     joinReasons(reasons),
	}
	return out
}

// intersect narrows set in place to the keep list.
func intersect(set map[string]bool, keep ...string) {
	keepSet := make(map[string]bool, len(keep))
	for _, k := range keep {
		keepSet[k] = true
	}
	for r := range set {
		if !keepSet[r] {
			delete(set, r)
		}
	}
}

// canonicalize returns the members of set in canonical route order.
func canonicalize(set map[string]bool) []string {
	var out []string
	for _, r := range canonicalRoutes {
		if set[r] {
			out = append(out, r)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		return indexOf(out[i]) < indexOf(out[j])
	})
	return out
}

func indexOf(route string) int {
	for i, r := range canonicalRoutes {
		if r == route {
			return i
		}
	}
	return len(canonicalRoutes)
}

func joinReasons(reasons []string) string {
	if len(reasons) == 0 {
		return "rule4 no restriction"
	}
	out := reasons[0]
	for _, r := range reasons[1:] {
		out += "; " + r
	}
	return out
}
