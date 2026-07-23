package telemetry

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func strptr(s string) *string { return &s }
func intptr(i int) *int       { return &i }

func readEvents(t *testing.T, path string) []Event {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var out []Event
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if len(sc.Bytes()) == 0 {
			continue
		}
		var ev Event
		if err := json.Unmarshal(sc.Bytes(), &ev); err != nil {
			t.Fatalf("unmarshal %q: %v", sc.Text(), err)
		}
		out = append(out, ev)
	}
	return out
}

func TestHalfThenComplete(t *testing.T) {
	path := filepath.Join(t.TempDir(), "d.jsonl")
	l, err := NewLogger(path, time.Minute)
	if err != nil {
		t.Fatal(err)
	}

	l.RecordDecision(Event{
		RequestID:      "r1",
		Route:          "premium",
		DecidedBy:      "tier1",
		Confidence:     0.9,
		RouteLatencyMS: 40,
	})
	l.CompleteDecision(Completion{
		RequestID:       "r1",
		Dispatch:        strptr("copilot:premium"),
		TTFTMS:          intptr(800),
		TotalMS:         intptr(9000),
		CompletionChars: intptr(1234),
	})
	l.Close()

	events := readEvents(t, path)
	if len(events) != 1 {
		t.Fatalf("got %d events, want 1", len(events))
	}
	ev := events[0]
	if ev.Route != "premium" || ev.DecidedBy != "tier1" {
		t.Fatalf("half fields lost: route=%s by=%s", ev.Route, ev.DecidedBy)
	}
	if ev.Dispatch == nil || *ev.Dispatch != "copilot:premium" {
		t.Fatalf("completion dispatch not merged: %v", ev.Dispatch)
	}
	if ev.RouteLatencyMS != 40 {
		t.Fatalf("route latency = %d, want 40", ev.RouteLatencyMS)
	}
}

func TestFlushPendingOnClose(t *testing.T) {
	path := filepath.Join(t.TempDir(), "d.jsonl")
	l, err := NewLogger(path, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	// Record a half that never completes; Close must flush it with null outcome.
	l.RecordDecision(Event{RequestID: "r2", Route: "base", DecidedBy: "default", RouteLatencyMS: 12})
	l.Close()

	events := readEvents(t, path)
	if len(events) != 1 {
		t.Fatalf("got %d events, want 1", len(events))
	}
	if events[0].Dispatch != nil {
		t.Fatalf("expected null dispatch on unflushed half, got %v", *events[0].Dispatch)
	}
}

func TestStats(t *testing.T) {
	path := filepath.Join(t.TempDir(), "d.jsonl")
	l, err := NewLogger(path, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	records := []struct {
		route, by string
		latency   int
	}{
		{"premium", "tier1", 50},
		{"base", "tier1", 30},
		{"local", "tier1", 20},
		{"base", "default", 10},
		{"premium", "tier0", 5},
	}
	for i, r := range records {
		l.RecordDecision(Event{RequestID: string(rune('a' + i)), Route: r.route, DecidedBy: r.by, RouteLatencyMS: r.latency})
		l.CompleteDecision(Completion{RequestID: string(rune('a' + i)), Dispatch: strptr("copilot:" + r.route)})
	}
	l.Close()

	s, err := ComputeStats(path)
	if err != nil {
		t.Fatal(err)
	}
	if s.Total != 5 {
		t.Fatalf("Total = %d, want 5", s.Total)
	}
	if s.ObolsSpent() != 2 {
		t.Fatalf("ObolsSpent = %d, want 2", s.ObolsSpent())
	}
	if s.CrossingsAverted() != 3 {
		t.Fatalf("CrossingsAverted = %d, want 3", s.CrossingsAverted())
	}
	if s.Completed != 5 {
		t.Fatalf("Completed = %d, want 5", s.Completed)
	}
}

func TestStatsMissingFile(t *testing.T) {
	s, err := ComputeStats(filepath.Join(t.TempDir(), "nope.jsonl"))
	if err != nil {
		t.Fatalf("missing file should not error: %v", err)
	}
	if s.Total != 0 {
		t.Fatalf("Total = %d, want 0", s.Total)
	}
}
