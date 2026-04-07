// Package config loads and validates pomo's TOML configuration file.
package config

import (
	"bytes"
	"fmt"
	"os"
	"strconv"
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

type TimerConfig struct {
	Work             Duration `toml:"work"`
	ShortBreak       Duration `toml:"short_break"`
	LongBreak        Duration `toml:"long_break"`
	CyclesBeforeLong int      `toml:"cycles_before_long"`
	AutoStartBreaks  bool     `toml:"auto_start_breaks"`
	AutoStartWork    bool     `toml:"auto_start_work"`
}

type NotificationConfig struct {
	Backend  string `toml:"backend"`
	Urgency  string `toml:"urgency"`
	OnStart  bool   `toml:"on_start"`
	OnFinish bool   `toml:"on_finish"`
	Sound    string `toml:"sound"`
	Voice    string `toml:"voice"`
}

type BehaviorConfig struct {
	IdleAfterBreak bool `toml:"idle_after_break"`
}

type DaemonConfig struct {
	Socket string `toml:"socket"`
	Log    string `toml:"log"`
}

// Duration is a time.Duration that parses from a TOML string like "25m".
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

// Defaults returns a Config with sensible defaults.
func Defaults() *Config {
	return &Config{
		Timer: TimerConfig{
			Work:             Duration{25 * time.Minute},
			ShortBreak:       Duration{5 * time.Minute},
			LongBreak:        Duration{15 * time.Minute},
			CyclesBeforeLong: 4,
		},
		Notification: NotificationConfig{
			Backend:  "freedesktop",
			Urgency:  "normal",
			OnFinish: true,
		},
		Behavior: BehaviorConfig{IdleAfterBreak: true},
	}
}

// Load reads the config file at path, merging over defaults.
// Returns defaults unchanged if the file does not exist.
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

// WriteDefault writes a commented default config to path.
// Does nothing if the file already exists.
func WriteDefault(path string) error {
	if _, err := os.Stat(path); err == nil {
		return nil
	}
	const tmpl = `# pomo configuration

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

// Set updates a single config key in the file at path, then writes it back.
// Accepted keys use dot notation, e.g. "timer.work" = "15m".
// Send a "reload" command to the daemon to apply changes live.
func Set(path, key, rawValue string) error {
	cfg, err := Load(path)
	if err != nil {
		return fmt.Errorf("loading config: %w", err)
	}
	if err := applyKey(cfg, key, rawValue); err != nil {
		return err
	}
	if err := validate(cfg); err != nil {
		return fmt.Errorf("config would be invalid after change: %w", err)
	}
	return write(path, cfg)
}

// write serializes cfg back to path as TOML (comments are not preserved).
func write(path string, cfg *Config) error {
	var buf bytes.Buffer
	if err := toml.NewEncoder(&buf).Encode(cfg); err != nil {
		return fmt.Errorf("encoding config: %w", err)
	}
	return os.WriteFile(path, buf.Bytes(), 0o644)
}

func applyKey(cfg *Config, key, value string) error {
	switch key {
	case "timer.work":
		d, err := parseDur(value)
		if err != nil {
			return err
		}
		cfg.Timer.Work = Duration{d}
	case "timer.short_break":
		d, err := parseDur(value)
		if err != nil {
			return err
		}
		cfg.Timer.ShortBreak = Duration{d}
	case "timer.long_break":
		d, err := parseDur(value)
		if err != nil {
			return err
		}
		cfg.Timer.LongBreak = Duration{d}
	case "timer.cycles_before_long":
		n, err := strconv.Atoi(value)
		if err != nil {
			return fmt.Errorf("invalid integer %q for %s", value, key)
		}
		cfg.Timer.CyclesBeforeLong = n
	case "timer.auto_start_breaks":
		b, err := strconv.ParseBool(value)
		if err != nil {
			return fmt.Errorf("invalid bool %q for %s", value, key)
		}
		cfg.Timer.AutoStartBreaks = b
	case "timer.auto_start_work":
		b, err := strconv.ParseBool(value)
		if err != nil {
			return fmt.Errorf("invalid bool %q for %s", value, key)
		}
		cfg.Timer.AutoStartWork = b
	case "notification.backend":
		cfg.Notification.Backend = value
	case "notification.urgency":
		cfg.Notification.Urgency = value
	case "notification.on_start":
		b, err := strconv.ParseBool(value)
		if err != nil {
			return fmt.Errorf("invalid bool %q for %s", value, key)
		}
		cfg.Notification.OnStart = b
	case "notification.on_finish":
		b, err := strconv.ParseBool(value)
		if err != nil {
			return fmt.Errorf("invalid bool %q for %s", value, key)
		}
		cfg.Notification.OnFinish = b
	case "notification.sound":
		cfg.Notification.Sound = value
	default:
		return fmt.Errorf(
			"unknown key %q\n\nSupported keys:\n"+
				"  timer.work, timer.short_break, timer.long_break\n"+
				"  timer.cycles_before_long, timer.auto_start_breaks, timer.auto_start_work\n"+
				"  notification.backend, notification.urgency\n"+
				"  notification.on_start, notification.on_finish, notification.sound",
			key,
		)
	}
	return nil
}

func parseDur(s string) (time.Duration, error) {
	d, err := time.ParseDuration(s)
	if err != nil {
		return 0, fmt.Errorf("invalid duration %q (use e.g. 25m, 1h30m, 90s): %w", s, err)
	}
	return d, nil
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
