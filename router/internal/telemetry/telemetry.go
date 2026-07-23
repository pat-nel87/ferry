// Package telemetry writes decision events as JSONL. A decision has two halves:
// the daemon records its half at /v1/route time; the extension completes it at
// /v1/decisions time. Halves not completed within the TTL are flushed with null
// outcome fields so every decision is logged even if dispatch never reports back.
package telemetry

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Event is one decision record. Outcome fields are pointers so an unreported
// outcome serializes as JSON null rather than a misleading zero.
type Event struct {
	SchemaVersion         int     `json:"schema_version"`
	TS                    string  `json:"ts"`
	RequestID             string  `json:"request_id"`
	Route                 string  `json:"route"`
	DecidedBy             string  `json:"decided_by"`
	Confidence            float64 `json:"confidence"`
	RouteLatencyMS        int     `json:"route_latency_ms"`
	Dispatch              *string `json:"dispatch"`
	FallbackReason        *string `json:"fallback_reason"`
	TTFTMS                *int    `json:"ttft_ms"`
	TotalMS               *int    `json:"total_ms"`
	ContextTokensEstimate int     `json:"context_tokens_estimate"`
	CompletionChars       *int    `json:"completion_chars"`
}

// Completion is the extension's /v1/decisions payload that finishes a record.
type Completion struct {
	RequestID       string  `json:"request_id"`
	Dispatch        *string `json:"dispatch"`
	FallbackReason  *string `json:"fallback_reason"`
	TTFTMS          *int    `json:"ttft_ms"`
	TotalMS         *int    `json:"total_ms"`
	CompletionChars *int    `json:"completion_chars"`
}

type pending struct {
	event    Event
	deadline time.Time
}

// Logger buffers decision halves and appends completed events to a JSONL file
// via a background writer, so HTTP handlers never block on disk.
type Logger struct {
	path string
	ttl  time.Duration

	mu      sync.Mutex
	pending map[string]*pending

	writeCh chan Event
	done    chan struct{}
	wg      sync.WaitGroup
}

// NewLogger opens (creating parent dirs) the JSONL log and starts the writer
// and sweeper goroutines.
func NewLogger(path string, ttl time.Duration) (*Logger, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, fmt.Errorf("telemetry: mkdir: %w", err)
	}
	l := &Logger{
		path:    path,
		ttl:     ttl,
		pending: make(map[string]*pending),
		writeCh: make(chan Event, 256),
		done:    make(chan struct{}),
	}
	l.wg.Add(2)
	go l.writeLoop()
	go l.sweepLoop()
	return l, nil
}

// RecordDecision buffers the daemon's half of a decision, keyed by request id.
// With no request id, the event is written immediately since it can never be
// completed.
func (l *Logger) RecordDecision(ev Event) {
	ev.SchemaVersion = 1
	if ev.TS == "" {
		ev.TS = Now()
	}
	if ev.RequestID == "" {
		l.enqueue(ev)
		return
	}
	l.mu.Lock()
	l.pending[ev.RequestID] = &pending{event: ev, deadline: time.Now().Add(l.ttl)}
	l.mu.Unlock()
}

// CompleteDecision merges an outcome into its buffered half and writes the full
// record. If no half is buffered (already swept, or completion arrived first),
// the outcome is written standalone rather than dropped.
func (l *Logger) CompleteDecision(c Completion) {
	l.mu.Lock()
	p, ok := l.pending[c.RequestID]
	if ok {
		delete(l.pending, c.RequestID)
	}
	l.mu.Unlock()

	var ev Event
	if ok {
		ev = p.event
	} else {
		ev = Event{SchemaVersion: 1, TS: Now(), RequestID: c.RequestID}
	}
	ev.Dispatch = c.Dispatch
	ev.FallbackReason = c.FallbackReason
	ev.TTFTMS = c.TTFTMS
	ev.TotalMS = c.TotalMS
	ev.CompletionChars = c.CompletionChars
	l.enqueue(ev)
}

func (l *Logger) enqueue(ev Event) {
	select {
	case l.writeCh <- ev:
	case <-l.done:
	}
}

func (l *Logger) writeLoop() {
	defer l.wg.Done()
	f, err := os.OpenFile(l.path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		// Without a log file we drain the channel so producers never block.
		for {
			select {
			case <-l.writeCh:
			case <-l.done:
				return
			}
		}
	}
	defer f.Close()
	for {
		select {
		case ev := <-l.writeCh:
			line, err := json.Marshal(ev)
			if err != nil {
				continue
			}
			f.Write(append(line, '\n'))
		case <-l.done:
			// Drain remaining buffered events before exiting.
			for {
				select {
				case ev := <-l.writeCh:
					if line, err := json.Marshal(ev); err == nil {
						f.Write(append(line, '\n'))
					}
				default:
					return
				}
			}
		}
	}
}

func (l *Logger) sweepLoop() {
	defer l.wg.Done()
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			l.sweep()
		case <-l.done:
			return
		}
	}
}

// sweep flushes pending halves past their deadline with null outcome fields.
func (l *Logger) sweep() {
	now := time.Now()
	var expired []Event
	l.mu.Lock()
	for id, p := range l.pending {
		if now.After(p.deadline) {
			expired = append(expired, p.event)
			delete(l.pending, id)
		}
	}
	l.mu.Unlock()
	for _, ev := range expired {
		l.enqueue(ev)
	}
}

// Close stops the goroutines, flushing pending halves and buffered writes.
func (l *Logger) Close() {
	// Flush all still-pending halves before shutting the writer.
	l.mu.Lock()
	var remaining []Event
	for id, p := range l.pending {
		remaining = append(remaining, p.event)
		delete(l.pending, id)
	}
	l.mu.Unlock()
	for _, ev := range remaining {
		l.enqueue(ev)
	}
	close(l.done)
	l.wg.Wait()
}

// Now returns an RFC3339 millisecond UTC timestamp.
func Now() string {
	return time.Now().UTC().Format("2006-01-02T15:04:05.000Z")
}
