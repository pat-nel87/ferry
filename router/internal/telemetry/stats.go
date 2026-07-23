package telemetry

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/pat-nel87/ferry/router/internal/config"
)

// Stats is a summary of the decision log.
type Stats struct {
	Total         int
	RouteCounts   map[string]int
	TierCounts    map[string]int
	FallbackCount int
	Completed     int
	LatencyP50    int
	LatencyP95    int
}

// ComputeStats reads the JSONL log and summarizes it. A missing file is an empty
// summary, not an error, so `ferry stats` works before any traffic.
func ComputeStats(path string) (Stats, error) {
	s := Stats{RouteCounts: map[string]int{}, TierCounts: map[string]int{}}
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return s, nil
		}
		return s, fmt.Errorf("stats: open %s: %w", path, err)
	}
	defer f.Close()

	var latencies []int
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var ev Event
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			continue // skip malformed lines rather than abort
		}
		s.Total++
		s.RouteCounts[ev.Route]++
		s.TierCounts[ev.DecidedBy]++
		latencies = append(latencies, ev.RouteLatencyMS)
		if ev.Dispatch != nil {
			s.Completed++
		}
		if ev.FallbackReason != nil && *ev.FallbackReason != "" {
			s.FallbackCount++
		}
	}
	if err := sc.Err(); err != nil {
		return s, fmt.Errorf("stats: scan: %w", err)
	}

	s.LatencyP50 = percentile(latencies, 50)
	s.LatencyP95 = percentile(latencies, 95)
	return s, nil
}

// ObolsSpent is the count of premium dispatches (lore accounting, derived at
// read time from the literal route field).
func (s Stats) ObolsSpent() int { return s.RouteCounts[config.RoutePremium] }

// CrossingsAverted is the count of requests served without a premium crossing.
func (s Stats) CrossingsAverted() int {
	return s.RouteCounts[config.RouteLocal] + s.RouteCounts[config.RouteBase]
}

// FallbackRate is the fraction of decisions that recorded a fallback reason.
func (s Stats) FallbackRate() float64 {
	if s.Total == 0 {
		return 0
	}
	return float64(s.FallbackCount) / float64(s.Total)
}

// Format renders the summary. The two lore accounting lines head the output;
// everything below is strictly literal.
func (s Stats) Format() string {
	var b strings.Builder
	fmt.Fprintf(&b, "obols spent:       %d\n", s.ObolsSpent())
	fmt.Fprintf(&b, "crossings averted: %d\n", s.CrossingsAverted())
	fmt.Fprintf(&b, "\n")
	fmt.Fprintf(&b, "total decisions:   %d\n", s.Total)
	fmt.Fprintf(&b, "completed:         %d\n", s.Completed)
	fmt.Fprintf(&b, "fallback rate:     %.1f%% (%d)\n", s.FallbackRate()*100, s.FallbackCount)
	fmt.Fprintf(&b, "route latency:     p50 %dms  p95 %dms\n", s.LatencyP50, s.LatencyP95)

	fmt.Fprintf(&b, "\nroute distribution:\n")
	writeDist(&b, s.RouteCounts, s.Total)
	fmt.Fprintf(&b, "\ntier distribution:\n")
	writeDist(&b, s.TierCounts, s.Total)
	return b.String()
}

func writeDist(b *strings.Builder, counts map[string]int, total int) {
	keys := make([]string, 0, len(counts))
	for k := range counts {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		pct := 0.0
		if total > 0 {
			pct = float64(counts[k]) / float64(total) * 100
		}
		fmt.Fprintf(b, "  %-10s %5d  (%.1f%%)\n", k, counts[k], pct)
	}
}

// percentile returns the p-th percentile (nearest-rank) of xs, or 0 if empty.
func percentile(xs []int, p int) int {
	if len(xs) == 0 {
		return 0
	}
	sorted := append([]int(nil), xs...)
	sort.Ints(sorted)
	rank := (p * len(sorted)) / 100
	if rank >= len(sorted) {
		rank = len(sorted) - 1
	}
	return sorted[rank]
}
