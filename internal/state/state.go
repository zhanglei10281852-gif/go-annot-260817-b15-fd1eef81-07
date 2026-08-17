// Package state provides idempotency markers so that committing a
// reconciliation run is safe to repeat: a second commit with the same run id
// is a no-op.
package state

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// Manager reads and writes committed-run markers inside a state directory.
type Manager struct {
	dir string
}

// CommitRecord is the content of a committed marker file.
type CommitRecord struct {
	RunID       string    `json:"run_id"`
	ReportPath  string    `json:"report_path"`
	Mode        string    `json:"mode"`
	CommittedAt time.Time `json:"committed_at"`
}

// New returns a manager backed by dir, creating it if needed.
func New(dir string) (*Manager, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("state dir %q: %w", dir, err)
	}
	return &Manager{dir: dir}, nil
}

// markerPath returns the path to the committed marker for runID.
func (m *Manager) markerPath(runID string) string {
	return filepath.Join(m.dir, runID+".committed.json")
}

// Committed reports whether a commit marker exists for runID and returns it.
func (m *Manager) Committed(runID string) (CommitRecord, bool, error) {
	raw, err := os.ReadFile(m.markerPath(runID))
	if err != nil {
		if os.IsNotExist(err) {
			return CommitRecord{}, false, nil
		}
		return CommitRecord{}, false, fmt.Errorf("read marker: %w", err)
	}
	var rec CommitRecord
	if err := json.Unmarshal(raw, &rec); err != nil {
		return CommitRecord{}, false, fmt.Errorf("parse marker: %w", err)
	}
	return rec, true, nil
}

// Commit writes a marker for runID. If a marker already exists the call is a
// no-op and returns the existing record and false (meaning "already committed").
func (m *Manager) Commit(runID, reportPath, mode string) (CommitRecord, bool, error) {
	if rec, ok, err := m.Committed(runID); err != nil {
		return CommitRecord{}, false, err
	} else if ok {
		return rec, false, nil
	}
	rec := CommitRecord{
		RunID:       runID,
		ReportPath:  reportPath,
		Mode:        mode,
		CommittedAt: time.Now().UTC(),
	}
	raw, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return CommitRecord{}, false, fmt.Errorf("marshal marker: %w", err)
	}
	if err := os.WriteFile(m.markerPath(runID), raw, 0o644); err != nil {
		return CommitRecord{}, false, fmt.Errorf("write marker: %w", err)
	}
	return rec, true, nil
}
