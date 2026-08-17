// Package audit provides an append-only, concurrency-safe audit logger that
// records every reconciliation step for later review and compliance.
package audit

import (
	"encoding/json"
	"fmt"
	"os"
	"sync"
	"time"
)

// Status is the outcome of an audit step.
type Status string

const (
	StatusStart   Status = "start"
	StatusSuccess Status = "success"
	StatusFailed  Status = "failed"
	StatusRetry   Status = "retry"
)

// Entry is a single audit log line.
type Entry struct {
	Time    time.Time      `json:"time"`
	RunID   string         `json:"run_id"`
	Step    string         `json:"step"`
	Status  Status         `json:"status"`
	Message string         `json:"message"`
	Detail  map[string]any `json:"detail,omitempty"`
}

// Logger writes JSON-lines audit entries to a file under a mutex.
type Logger struct {
	mu    sync.Mutex
	f     *os.File
	runID string
}

// New opens (creating/appending) an audit log at path bound to runID.
func New(path, runID string) (*Logger, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return nil, fmt.Errorf("open audit log %q: %w", path, err)
	}
	return &Logger{f: f, runID: runID}, nil
}

// Log appends an entry. It never panics on marshalling failure.
func (l *Logger) Log(step string, status Status, message string, detail map[string]any) error {
	if l == nil {
		return nil
	}
	e := Entry{
		Time:    time.Now().UTC(),
		RunID:   l.runID,
		Step:    step,
		Status:  status,
		Message: message,
		Detail:  detail,
	}
	raw, err := json.Marshal(e)
	if err != nil {
		return fmt.Errorf("marshal audit entry: %w", err)
	}
	raw = append(raw, '\n')
	l.mu.Lock()
	defer l.mu.Unlock()
	if _, err := l.f.Write(raw); err != nil {
		return fmt.Errorf("write audit entry: %w", err)
	}
	return nil
}

// Close flushes and closes the underlying file.
func (l *Logger) Close() error {
	if l == nil || l.f == nil {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.f.Close()
}

// RunID returns the bound run identifier.
func (l *Logger) RunID() string { return l.runID }
