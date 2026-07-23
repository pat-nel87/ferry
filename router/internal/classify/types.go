// Package classify implements the two-tier routing decision: deterministic
// tier-0 rules, then tier-1 centroid similarity. No presentation-layer
// vocabulary appears here; routes are the literal local/base/premium.
package classify

// decided_by values reported in the route response.
const (
	DecidedTier0   = "tier0"
	DecidedTier1   = "tier1"
	DecidedDefault = "default"
)

// Request is the classification input, mirroring the POST /v1/route body.
// Only the last user message and metadata are present by design; no full
// conversation or file contents ever reach the daemon.
type Request struct {
	LastUserMessage       string
	ContextTokensEstimate int
	MessageCount          int
	HasTools              bool
	IsAgentContinuation   bool
	LanguageHints         []string
}

// Decision is the routing outcome.
type Decision struct {
	Route      string
	Confidence float64
	DecidedBy  string
	Reason     string
}
