// Package runtime resolves XDG-compliant paths used by pomo at runtime.
package runtime

import (
	"fmt"
	"os"
	"path/filepath"
)

// Paths holds all filesystem locations used by pomo.
type Paths struct {
	// Socket is the Unix domain socket used for daemon ↔ client IPC.
	// Lives in $XDG_RUNTIME_DIR/pomo/ which the kernel cleans up on logout.
	Socket string

	// StateFile is the atomic snapshot of current daemon state.
	// Lives in ~/.local/state/pomo/ and survives reboots.
	StateFile string

	// LogFile is where the daemon writes structured log output.
	LogFile string

	// HistoryFile is the append-only JSONL session record.
	HistoryFile string

	// ConfigFile is the user configuration (TOML).
	ConfigFile string
}

// DefaultPaths computes the canonical path set from XDG environment variables,
// falling back to the standard defaults when variables are unset.
func DefaultPaths() (*Paths, error) {
	runtimeDir, err := xdgRuntimeDir()
	if err != nil {
		return nil, err
	}

	home, err := os.UserHomeDir()
	if err != nil {
		return nil, fmt.Errorf("cannot determine home directory: %w", err)
	}

	stateHome := envOr("XDG_STATE_HOME", filepath.Join(home, ".local", "state"))
	dataHome := envOr("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))
	configHome := envOr("XDG_CONFIG_HOME", filepath.Join(home, ".config"))

	return &Paths{
		Socket:      filepath.Join(runtimeDir, "pomo", "pomo.sock"),
		StateFile:   filepath.Join(stateHome, "pomo", "state.json"),
		LogFile:     filepath.Join(stateHome, "pomo", "pomd.log"),
		HistoryFile: filepath.Join(dataHome, "pomo", "history.jsonl"),
		ConfigFile:  filepath.Join(configHome, "pomo", "config.toml"),
	}, nil
}

// EnsureDirs creates all directories required by the daemon.
// Safe to call on every daemon startup.
func EnsureDirs(p *Paths) error {
	dirs := []string{
		filepath.Dir(p.Socket),
		filepath.Dir(p.StateFile),
		filepath.Dir(p.HistoryFile),
		filepath.Dir(p.ConfigFile),
	}
	for _, d := range dirs {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return fmt.Errorf("cannot create directory %s: %w", d, err)
		}
	}
	return nil
}

// xdgRuntimeDir returns $XDG_RUNTIME_DIR, or an error if unset.
// According to the XDG spec, this variable MUST be set by a login manager.
// We do not silently fall back to /tmp to avoid creating world-readable sockets.
func xdgRuntimeDir() (string, error) {
	dir := os.Getenv("XDG_RUNTIME_DIR")
	if dir == "" {
		return "", fmt.Errorf(
			"XDG_RUNTIME_DIR is not set; ensure you are running inside a proper user session " +
				"(PAM/systemd login manager sets this automatically)",
		)
	}
	return dir, nil
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
