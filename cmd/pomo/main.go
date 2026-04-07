package main

import (
	"fmt"
	"os"

	"github.com/spf13/cobra"

	"github.com/wakeupfern/pomo/internal/app"
	"github.com/wakeupfern/pomo/internal/config"
	"github.com/wakeupfern/pomo/internal/daemon"
	"github.com/wakeupfern/pomo/internal/runtime"
	"github.com/wakeupfern/pomo/internal/version"
)

func main() {
	if err := rootCmd().Execute(); err != nil {
		os.Exit(1)
	}
}

func rootCmd() *cobra.Command {
	root := &cobra.Command{
		Use:          "pomo",
		Short:        "Pomodoro timer daemon and client",
		SilenceUsage: true,
	}
	root.AddCommand(
		daemonCmd(),
		startCmd(),
		pauseCmd(),
		resumeCmd(),
		stopCmd(),
		statusCmd(),
		cyclesCmd(),
		todayCmd(),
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
		RunE: func(cmd *cobra.Command, _ []string) error {
			paths, cfg, err := loadPaths()
			if err != nil {
				return err
			}
			// Write default config if missing.
			if err := config.WriteDefault(paths.ConfigFile); err != nil {
				fmt.Fprintf(os.Stderr, "pomo: warning: cannot write default config: %v\n", err)
			}
			return daemon.Run(cfg, paths)
		},
	}
}

// ─── start ────────────────────────────────────────────────────────────────────

func startCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "start [work|break|long]",
		Short: "Start a session (default: work)",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			client, err := newClient()
			if err != nil {
				return err
			}
			mode := "work"
			if len(args) > 0 {
				mode = args[0]
			}
			return client.Start(mode)
		},
	}
}

// ─── pause ────────────────────────────────────────────────────────────────────

func pauseCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "pause",
		Short: "Pause the running session",
		RunE: func(_ *cobra.Command, _ []string) error {
			client, err := newClient()
			if err != nil {
				return err
			}
			return client.Pause()
		},
	}
}

// ─── resume ───────────────────────────────────────────────────────────────────

func resumeCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "resume",
		Short: "Resume the paused session",
		RunE: func(_ *cobra.Command, _ []string) error {
			client, err := newClient()
			if err != nil {
				return err
			}
			return client.Resume()
		},
	}
}

// ─── stop ─────────────────────────────────────────────────────────────────────

func stopCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "stop",
		Short: "Stop the current session (marks it as interrupted)",
		RunE: func(_ *cobra.Command, _ []string) error {
			client, err := newClient()
			if err != nil {
				return err
			}
			return client.Stop()
		},
	}
}

// ─── status ───────────────────────────────────────────────────────────────────

func statusCmd() *cobra.Command {
	var jsonOut bool
	cmd := &cobra.Command{
		Use:   "status",
		Short: "Show current session status",
		RunE: func(_ *cobra.Command, _ []string) error {
			client, err := newClient()
			if err != nil {
				return err
			}
			return client.Status(jsonOut)
		},
	}
	cmd.Flags().BoolVar(&jsonOut, "json", false, "output as JSON")
	return cmd
}

// ─── cycles ───────────────────────────────────────────────────────────────────

func cyclesCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "cycles",
		Short: "Show completed work sessions today",
		RunE: func(_ *cobra.Command, _ []string) error {
			client, err := newClient()
			if err != nil {
				return err
			}
			return client.Cycles()
		},
	}
}

// ─── today ────────────────────────────────────────────────────────────────────

func todayCmd() *cobra.Command {
	var jsonOut bool
	cmd := &cobra.Command{
		Use:   "today",
		Short: "Show today's session summary",
		RunE: func(_ *cobra.Command, _ []string) error {
			client, err := newClient()
			if err != nil {
				return err
			}
			return client.Today(jsonOut)
		},
	}
	cmd.Flags().BoolVar(&jsonOut, "json", false, "output as JSON")
	return cmd
}

// ─── shutdown ─────────────────────────────────────────────────────────────────

func shutdownCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "shutdown",
		Short: "Ask the daemon to exit cleanly",
		RunE: func(_ *cobra.Command, _ []string) error {
			client, err := newClient()
			if err != nil {
				return err
			}
			return client.Shutdown()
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
	// Allow config to override socket/log paths.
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
