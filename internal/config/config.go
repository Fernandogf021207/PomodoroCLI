// Package config loads and validates pomo's TOML configuration file.
package config

import (
	"fmt"
	"os"
	"time"

	"github.com/BurntSushi/toml"
)

// Config is the top-level configuration structure.
type Config struct {
	Timer        TimerConfig        `toml:"timer"`
	Notification NotificationConfig `toml:"notification"`
	Behavior     BehaviorConfig     `toml:"behavior"`
	Daemon       DaemonConfig       `toml:"daemon"`
}

// TimerConfig holds duration settings for each session type.
type TimerConfig struct {
	Work              Duration `toml:"work"`
	ShortBreak        Duration `toml:"short_break"`
	LongBreak         Duration `toml:"long_break"`
	CyclesBeforeLong  int      `toml:"cycles_before_long"`
	AutoStartBreaks   bool     `toml:"auto_start_breaks"`
	AutoStartWork     bool     `toml:"auto_start_work"`
}

// NotificationConfig controls how and when notifications are sent.
type NotificationConfig struct {
	Backend  string `toml:"backend"`  // "freedesktop" | "none"
	Urgency  string `toml:"urgency"`  // "low" | "normal" | "critical"
	OnStart  bool   `toml:"on_start"`
	OnFinish bool   `toml:"on_finish"`
	Sound    string `toml:"sound"`    // path to audio file, empty = off
	Voice    string `toml:"voice"`    // reserved, empty = off
}

// BehaviorConfig controls lifecycle behaviour.
type BehaviorConfig struct {
	IdleAfterBreak bool `toml:"idle_after_break"`
}

// DaemonConfig holds low-level daemon settings.
type DaemonConfig struct {
	Socket string `toml:"socket"` // overrides XDG default when non-empty
	Log    string `toml:"log"`    // overrides XDG default when non-empty
}

// Duration is a time.Duration that can be parsed from a TOML string like "25m".
type Duration struct {
	time.Duration
}

func (d *Duration) UnmarshalText(text []byte) error {
	dur, err := time.ParseDuration(string(text))
	if err != nil {
		return fmt.Errorf("invalid duration %q: %w", string(text), err)
	}
	d.Duration = dur
	return nil
}

func (d Duration) MarshalText() ([]byte, error) {
	return []byte(d.Duration.String()), nil
}

// Defaults returns a Config populated with sensible defaults.
func Defaults() *Config {
	return &Config{
		Timer: TimerConfig{
			Work:             Duration{25 * time.Minute},
			ShortBreak:       Duration{5 * time.Minute},
			LongBreak:        Duration{15 * time.Minute},
			CyclesBeforeLong: 4,
			AutoStartBreaks:  false,
			AutoStartWork:    false,
		},
		Notification: NotificationConfig{
			Backend:  "freedesktop",
			Urgency:  "normal",
			OnStart:  false,
			OnFinish: true,
		},
		Behavior: BehaviorConfig{
			IdleAfterBreak: true,
		},
	}
}

// Load reads the config file at path and merges it over the defaults.
// If the file does not exist, the defaults are returned unchanged — first-run friendly.
func Load(path string) (*Config, error) {
	cfg := Defaults()

	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return cfg, nil
		}
		return nil, fmt.Errorf("reading config %s: %w", path, err)
	}

	if _, err := toml.Decode(string(data), cfg); err != nil {
		return nil, fmt.Errorf("parsing config %s: %w", path, err)
	}

	if err := validate(cfg); err != nil {
		return nil, fmt.Errorf("invalid config: %w", err)
	}

	return cfg, nil
}

// WriteDefault writes a commented default config file to path.
// It does nothing if the file already exists.
func WriteDefault(path string) error {
	if _, err := os.Stat(path); err == nil {
		return nil // already exists
	}

	const tmpl = `# pomo configuration
# https://github.com/wakeupfern/pomo

[timer]
work               = "25m"
short_break        = "5m"
long_break         = "15m"
cycles_before_long = 4
auto_start_breaks  = false
auto_start_work    = false

[notification]
backend   = "freedesktop"   # freedesktop | none
urgency   = "normal"        # low | normal | critical
on_start  = false
on_finish = true
sound     = ""              # path to .wav/.ogg, empty = off
voice     = ""              # reserved, empty = off

[behavior]
idle_after_break = true

[daemon]
socket = ""   # default: $XDG_RUNTIME_DIR/pomo/pomo.sock
log    = ""   # default: ~/.local/state/pomo/pomd.log
`
	return os.WriteFile(path, []byte(tmpl), 0o644)
}

func validate(cfg *Config) error {
	if cfg.Timer.Work.Duration <= 0 {
		return fmt.Errorf("timer.work must be positive")
	}
	if cfg.Timer.ShortBreak.Duration <= 0 {
		return fmt.Errorf("timer.short_break must be positive")
	}
	if cfg.Timer.LongBreak.Duration <= 0 {
		return fmt.Errorf("timer.long_break must be positive")
	}
	if cfg.Timer.CyclesBeforeLong < 1 {
		return fmt.Errorf("timer.cycles_before_long must be >= 1")
	}
	switch cfg.Notification.Backend {
	case "freedesktop", "none", "":
	default:
		return fmt.Errorf("notification.backend %q is not valid (use freedesktop or none)", cfg.Notification.Backend)
	}
	switch cfg.Notification.Urgency {
	case "low", "normal", "critical", "":
	default:
		return fmt.Errorf("notification.urgency %q is not valid", cfg.Notification.Urgency)
	}
	return nil
}
