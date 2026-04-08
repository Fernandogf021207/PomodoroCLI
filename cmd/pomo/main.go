package main

import (
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/wakeupfern/pomo/internal/app"
	"github.com/wakeupfern/pomo/internal/config"
	"github.com/wakeupfern/pomo/internal/daemon"
	"github.com/wakeupfern/pomo/internal/runtime"
	"github.com/wakeupfern/pomo/internal/tui"
	"github.com/wakeupfern/pomo/internal/version"
)

func main() {
	// Wire config.Set into the app package to avoid an import cycle.
	app.SetConfigSetFn(config.Set)

	if err := rootCmd().Execute(); err != nil {
		os.Exit(1)
	}
}

func rootCmd() *cobra.Command {
	root := &cobra.Command{
		Use:          "pomo",
		Short:        "Pomodoro timer — daemon and client",
		SilenceUsage: true,
	}
	root.AddCommand(
		daemonCmd(),
		startCmd(),
		pauseCmd(),
		resumeCmd(),
		stopCmd(),
		statusCmd(),
		watchCmd(),
		cyclesCmd(),
		todayCmd(),
		reloadCmd(),
		configCmd(),
		shutdownCmd(),
		versionCmd(),
	)
	return root
}

// ─── daemon ───────────────────────────────────────────────────────────────────

func daemonCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "daemon",
		Short: "Start the pomo daemon (usually managed by systemd)",
		RunE: func(_ *cobra.Command, _ []string) error {
			paths, cfg, err := loadPaths()
			if err != nil {
				return err
			}
			if err := config.WriteDefault(paths.ConfigFile); err != nil {
				fmt.Fprintf(os.Stderr, "pomo: warning: cannot write default config: %v\n", err)
			}
			return daemon.Run(cfg, paths)
		},
	}
}

// ─── start ────────────────────────────────────────────────────────────────────

func startCmd() *cobra.Command {
	var detach bool
	cmd := &cobra.Command{
		Use:   "start [work|break|long]",
		Short: "Start a session (default: work)",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			paths, _, err := loadPaths()
			if err != nil {
				return err
			}
			client := app.NewClient(paths)
			mode := "work"
			if len(args) > 0 {
				mode = args[0]
			}
			if err := client.Start(mode); err != nil {
				return err
			}
			if !detach {
				return tui.Watch(paths.Socket)
			}
			return nil
		},
	}
	cmd.Flags().BoolVarP(&detach, "detach", "d", false, "don't show live progress bar after starting")
	return cmd
}

// ─── pause / resume / stop ────────────────────────────────────────────────────

func pauseCmd() *cobra.Command {
	var detach bool
	cmd := &cobra.Command{
		Use:   "pause",
		Short: "Pause the running session",
		RunE: func(_ *cobra.Command, _ []string) error {
			paths, _, err := loadPaths()
			if err != nil {
				return err
			}
			client := app.NewClient(paths)
			if err := client.Pause(); err != nil {
				return err
			}
			if !detach {
				return tui.Watch(paths.Socket)
			}
			return nil
		},
	}
	cmd.Flags().BoolVarP(&detach, "detach", "d", false, "don't show live progress bar after pausing")
	return cmd
}

func resumeCmd() *cobra.Command {
	var detach bool
	cmd := &cobra.Command{
		Use:   "resume",
		Short: "Resume the paused session",
		RunE: func(_ *cobra.Command, _ []string) error {
			paths, _, err := loadPaths()
			if err != nil {
				return err
			}
			client := app.NewClient(paths)
			if err := client.Resume(); err != nil {
				return err
			}
			if !detach {
				return tui.Watch(paths.Socket)
			}
			return nil
		},
	}
	cmd.Flags().BoolVarP(&detach, "detach", "d", false, "don't show live progress bar after resuming")
	return cmd
}

func stopCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "stop",
		Short: "Stop and mark the current session as interrupted",
		RunE: func(_ *cobra.Command, _ []string) error {
			c, err := newClient()
			if err != nil {
				return err
			}
			// After stop the daemon returns to idle; watch would show the
			// idle screen which is not useful, so --watch is not offered here.
			return c.Stop()
		},
	}
}

// ─── status ───────────────────────────────────────────────────────────────────

func statusCmd() *cobra.Command {
	var jsonOut bool
	var detach bool
	cmd := &cobra.Command{
		Use:   "status",
		Short: "Show current session status",
		RunE: func(_ *cobra.Command, _ []string) error {
			paths, _, err := loadPaths()
			if err != nil {
				return err
			}
			if !detach && !jsonOut {
				return tui.Watch(paths.Socket)
			}
			c := app.NewClient(paths)
			return c.Status(jsonOut)
		},
	}
	cmd.Flags().BoolVar(&jsonOut, "json", false, "output as JSON")
	cmd.Flags().BoolVarP(&detach, "detach", "d", false, "show a single-line static status summary")
	return cmd
}

// ─── watch ────────────────────────────────────────────────────────────────────

func watchCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "watch",
		Short: "Live progress bar — updates every second (Ctrl+C to exit)",
		RunE: func(_ *cobra.Command, _ []string) error {
			paths, _, err := loadPaths()
			if err != nil {
				return err
			}
			return tui.Watch(paths.Socket)
		},
	}
}

// ─── cycles / today ───────────────────────────────────────────────────────────

func cyclesCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "cycles",
		Short: "Show completed work sessions today",
		RunE: func(_ *cobra.Command, _ []string) error {
			c, err := newClient()
			if err != nil {
				return err
			}
			return c.Cycles()
		},
	}
}

func todayCmd() *cobra.Command {
	var jsonOut bool
	cmd := &cobra.Command{
		Use:   "today",
		Short: "Show today's session summary",
		RunE: func(_ *cobra.Command, _ []string) error {
			c, err := newClient()
			if err != nil {
				return err
			}
			return c.Today(jsonOut)
		},
	}
	cmd.Flags().BoolVar(&jsonOut, "json", false, "output as JSON")
	return cmd
}

// ─── reload / shutdown ────────────────────────────────────────────────────────

func reloadCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "reload",
		Short: "Ask the daemon to re-read its config file",
		RunE: func(_ *cobra.Command, _ []string) error {
			c, err := newClient()
			if err != nil {
				return err
			}
			return c.Reload()
		},
	}
}

func shutdownCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "shutdown",
		Short: "Ask the daemon to exit cleanly",
		RunE: func(_ *cobra.Command, _ []string) error {
			c, err := newClient()
			if err != nil {
				return err
			}
			return c.Shutdown()
		},
	}
}

// ─── config ───────────────────────────────────────────────────────────────────

func configCmd() *cobra.Command {
	cfg := &cobra.Command{
		Use:   "config",
		Short: "Manage pomo configuration",
	}
	cfg.AddCommand(configSetCmd(), configGetCmd())
	return cfg
}

func configSetCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "set <key>=<value>",
		Short: "Set a config key (e.g. timer.work=15m)",
		Example: `  pomo config set timer.work=15m
  pomo config set timer.short_break=5m
  pomo config set notification.on_start=true`,
		Args: cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			paths, _, err := loadPaths()
			if err != nil {
				return err
			}
			parts := strings.SplitN(args[0], "=", 2)
			if len(parts) != 2 {
				return fmt.Errorf("expected key=value, got %q", args[0])
			}
			c := app.NewClient(paths)
			return c.ConfigSet(paths.ConfigFile, parts[0], parts[1])
		},
	}
}

func configGetCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "get",
		Short: "Show the path to the config file",
		RunE: func(_ *cobra.Command, _ []string) error {
			paths, _, err := loadPaths()
			if err != nil {
				return err
			}
			fmt.Println(paths.ConfigFile)
			return nil
		},
	}
}

// ─── version ──────────────────────────────────────────────────────────────────

func versionCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print version information",
		Run: func(_ *cobra.Command, _ []string) {
			fmt.Printf("pomo %s (%s)\n", version.Version, version.Commit)
		},
	}
}

// ─── shared helpers ───────────────────────────────────────────────────────────

func loadPaths() (*runtime.Paths, *config.Config, error) {
	paths, err := runtime.DefaultPaths()
	if err != nil {
		return nil, nil, err
	}
	cfg, err := config.Load(paths.ConfigFile)
	if err != nil {
		return nil, nil, err
	}
	if cfg.Daemon.Socket != "" {
		paths.Socket = cfg.Daemon.Socket
	}
	if cfg.Daemon.Log != "" {
		paths.LogFile = cfg.Daemon.Log
	}
	return paths, cfg, nil
}

func newClient() (*app.Client, error) {
	paths, _, err := loadPaths()
	if err != nil {
		return nil, err
	}
	return app.NewClient(paths), nil
}
