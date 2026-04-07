// Package state handles atomic read/write of the daemon's runtime snapshot file.
package state

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/wakeupfern/pomo/internal/ipc"
)

// Snapshot is persisted to state.json on every state transition.
// It is NOT the source of truth for historical stats — history.jsonl is.
type Snapshot struct {
	Mode        ipc.Mode  `json:"mode"`
	Phase       ipc.Phase `json:"phase"`
	StartedAt   string    `json:"started_at,omitempty"`
	EndsAt      string    `json:"ends_at,omitempty"`
	DurationS   int64     `json:"duration_s"`
	ElapsedS    int64     `json:"elapsed_s"`
	RemainingS  int64     `json:"remaining_s"`
	PausedAt    string    `json:"paused_at,omitempty"`
}

// IdleSnapshot returns a snapshot representing the idle state.
func IdleSnapshot() Snapshot {
	return Snapshot{Phase: ipc.PhaseIdle}
}

// Write atomically writes snap to path.
// It writes to a sibling temp file and renames to avoid partial reads.
func Write(path string, snap Snapshot) error {
	b, err := json.MarshalIndent(snap, "", "  ")
	if err != nil {
		return fmt.Errorf("state marshal: %w", err)
	}
	b = append(b, '\n')

	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return fmt.Errorf("state write tmp: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		return fmt.Errorf("state rename: %w", err)
	}
	return nil
}

// Read loads and decodes the snapshot from path.
// Returns an idle snapshot if the file does not exist.
func Read(path string) (Snapshot, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return IdleSnapshot(), nil
		}
		return Snapshot{}, fmt.Errorf("state read %s: %w", path, err)
	}
	var snap Snapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return Snapshot{}, fmt.Errorf("state decode: %w", err)
	}
	return snap, nil
}

// Clear removes the state file (e.g., on clean shutdown).
func Clear(path string) error {
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("state clear: %w", err)
	}
	// Also remove any leftover temp file.
	_ = os.Remove(filepath.Dir(path) + "/.tmp")
	return nil
}
