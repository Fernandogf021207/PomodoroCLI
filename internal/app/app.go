// Package app implements the CLI client commands that communicate with the daemon.
package app

import (
	"encoding/json"
	"fmt"
	"net"
	"os"
	"time"

	"github.com/wakeupfern/pomo/internal/ipc"
	"github.com/wakeupfern/pomo/internal/runtime"
)

// Client wraps an IPC connection to the daemon.
type Client struct {
	socketPath string
}

// NewClient returns a Client that will connect to the daemon socket.
func NewClient(paths *runtime.Paths) *Client {
	return &Client{socketPath: paths.Socket}
}

// Send opens a short-lived connection, sends req, reads the response, and returns it.
func (c *Client) Send(req ipc.Request) (ipc.Response, error) {
	conn, err := net.DialTimeout("unix", c.socketPath, 3*time.Second)
	if err != nil {
		return ipc.Response{}, fmt.Errorf(
			"cannot connect to pomo daemon at %s\n"+
				"  Is the daemon running? Try: pomo daemon  or  systemctl --user start pomo",
			c.socketPath,
		)
	}
	defer conn.Close()

	if err := ipc.Send(conn, req); err != nil {
		return ipc.Response{}, fmt.Errorf("send: %w", err)
	}
	var resp ipc.Response
	if err := ipc.Recv(conn, &resp); err != nil {
		return ipc.Response{}, fmt.Errorf("recv: %w", err)
	}
	return resp, nil
}

// ─── command helpers ──────────────────────────────────────────────────────────

// Start sends a start command for the given mode alias ("work", "break", "long").
func (c *Client) Start(modeAlias string) error {
	mode := resolveMode(modeAlias)
	req, err := ipc.NewRequestWithArgs(ipc.CmdStart, ipc.StartArgs{Mode: mode})
	if err != nil {
		return err
	}
	resp, err := c.Send(req)
	if err != nil {
		return err
	}
	if !resp.Ok {
		return rpcError(resp)
	}

	var data ipc.StatusData
	if err := json.Unmarshal(resp.Data, &data); err != nil {
		return err
	}
	printStatus(data)
	return nil
}

// Pause sends a pause command.
func (c *Client) Pause() error {
	return c.simpleCmd(ipc.CmdPause, func(resp ipc.Response) error {
		var data ipc.StatusData
		if err := json.Unmarshal(resp.Data, &data); err != nil {
			return err
		}
		printStatus(data)
		return nil
	})
}

// Resume sends a resume command.
func (c *Client) Resume() error {
	return c.simpleCmd(ipc.CmdResume, func(resp ipc.Response) error {
		var data ipc.StatusData
		if err := json.Unmarshal(resp.Data, &data); err != nil {
			return err
		}
		printStatus(data)
		return nil
	})
}

// Stop sends a stop command.
func (c *Client) Stop() error {
	return c.simpleCmd(ipc.CmdStop, func(_ ipc.Response) error {
		fmt.Println("session stopped.")
		return nil
	})
}

// Status sends a status command and prints or returns JSON.
func (c *Client) Status(asJSON bool) error {
	req := ipc.NewRequest(ipc.CmdStatus)
	resp, err := c.Send(req)
	if err != nil {
		return err
	}
	if !resp.Ok {
		return rpcError(resp)
	}

	if asJSON {
		fmt.Println(string(resp.Data))
		return nil
	}

	var data ipc.StatusData
	if err := json.Unmarshal(resp.Data, &data); err != nil {
		return err
	}
	printStatus(data)
	return nil
}

// Cycles prints today's completed work cycle count.
func (c *Client) Cycles() error {
	return c.simpleCmd(ipc.CmdCycles, func(resp ipc.Response) error {
		var data ipc.CyclesData
		if err := json.Unmarshal(resp.Data, &data); err != nil {
			return err
		}
		fmt.Printf("completed work sessions today: %d\n", data.CompletedToday)
		return nil
	})
}

// Today prints today's session summary.
func (c *Client) Today(asJSON bool) error {
	req := ipc.NewRequest(ipc.CmdToday)
	resp, err := c.Send(req)
	if err != nil {
		return err
	}
	if !resp.Ok {
		return rpcError(resp)
	}

	if asJSON {
		fmt.Println(string(resp.Data))
		return nil
	}

	var data ipc.TodayData
	if err := json.Unmarshal(resp.Data, &data); err != nil {
		return err
	}
	printToday(data)
	return nil
}

// Shutdown asks the daemon to exit.
func (c *Client) Shutdown() error {
	return c.simpleCmd(ipc.CmdShutdown, func(_ ipc.Response) error {
		fmt.Println("daemon shutting down.")
		return nil
	})
}

// Reload tells the daemon to re-read its config file.
func (c *Client) Reload() error {
	return c.simpleCmd(ipc.CmdReload, func(_ ipc.Response) error {
		fmt.Println("daemon config reloaded.")
		return nil
	})
}

// ConfigSet updates a single config key in the file and asks the daemon to reload.
// configPath is the path to config.toml (resolved from XDG paths).
func (c *Client) ConfigSet(configPath, key, value string) error {
	// Lazy import to avoid circular dependency — config is only needed here.
	// We call the global config.Set which modifies the file.
	if err := configSet(configPath, key, value); err != nil {
		return err
	}
	fmt.Printf("config: %s = %s\n", key, value)
	// Ask daemon to reload; warn but don't fail if daemon isn't running.
	if err := c.Reload(); err != nil {
		fmt.Fprintf(os.Stderr, "warning: config saved but daemon reload failed (%v)\n", err)
		fmt.Fprintln(os.Stderr, "  restart the daemon to apply changes")
	}
	return nil
}

// configSet is a package-level var so it can be set by main to avoid import cycles.
var configSet func(path, key, value string) error

// SetConfigSetFn wires the config.Set function at startup.
func SetConfigSetFn(fn func(path, key, value string) error) { configSet = fn }

// ─── internal helpers ─────────────────────────────────────────────────────────

func (c *Client) simpleCmd(cmd string, handle func(ipc.Response) error) error {
	req := ipc.NewRequest(cmd)
	resp, err := c.Send(req)
	if err != nil {
		return err
	}
	if !resp.Ok {
		return rpcError(resp)
	}
	return handle(resp)
}

func resolveMode(alias string) ipc.Mode {
	switch alias {
	case "break", "short", "short_break":
		return ipc.ModeShortBreak
	case "long", "long_break":
		return ipc.ModeLongBreak
	default:
		return ipc.ModeWork
	}
}

func rpcError(resp ipc.Response) error {
	if resp.Error != nil {
		return fmt.Errorf("%s: %s", resp.Error.Code, resp.Error.Message)
	}
	return fmt.Errorf("daemon returned an error")
}

// ─── printing ─────────────────────────────────────────────────────────────────

func printStatus(d ipc.StatusData) {
	if d.Phase == ipc.PhaseIdle {
		fmt.Println("status: idle")
		return
	}

	modeStr := modeLabel(d.Mode)
	phaseStr := string(d.Phase)

	fmt.Printf("status:   %s (%s)\n", modeStr, phaseStr)
	if d.DurationS > 0 {
		fmt.Printf("duration: %s\n", formatSecs(d.DurationS))
		fmt.Printf("elapsed:  %s\n", formatSecs(d.ElapsedS))
		fmt.Printf("remaining:%s\n", formatSecs(d.RemainingS))
	}
	if d.EndsAt != "" {
		if t, err := time.Parse(time.RFC3339, d.EndsAt); err == nil {
			fmt.Printf("ends at:  %s\n", t.Local().Format("15:04:05"))
		}
	}
	if d.PausedAt != "" {
		if t, err := time.Parse(time.RFC3339, d.PausedAt); err == nil {
			fmt.Printf("paused at:%s\n", t.Local().Format("15:04:05"))
		}
	}
}

func printToday(d ipc.TodayData) {
	if len(d.Entries) == 0 {
		fmt.Println("no sessions recorded today.")
		return
	}
	fmt.Printf("today: %d work session(s) completed\n", d.CompletedWork)
	fmt.Printf("  work:  %s\n", formatSecs(d.TotalWorkS))
	fmt.Printf("  break: %s\n", formatSecs(d.TotalBreakS))
	fmt.Println()
	for _, e := range d.Entries {
		status := "✓"
		if e.Interrupted {
			status = "✗"
		} else if !e.Completed {
			status = "?"
		}
		ts := e.Ts
		if t, err := time.Parse(time.RFC3339, e.Ts); err == nil {
			ts = t.Local().Format("15:04")
		}
		fmt.Printf("  %s %s  %-12s  %s\n", status, ts, modeLabel(e.Mode), formatSecs(e.DurationS))
	}
}

func modeLabel(m ipc.Mode) string {
	switch m {
	case ipc.ModeWork:
		return "work"
	case ipc.ModeShortBreak:
		return "short break"
	case ipc.ModeLongBreak:
		return "long break"
	}
	return string(m)
}

func formatSecs(s int64) string {
	d := time.Duration(s) * time.Second
	h := int(d.Hours())
	m := int(d.Minutes()) % 60
	sec := int(d.Seconds()) % 60
	if h > 0 {
		return fmt.Sprintf("%dh%02dm%02ds", h, m, sec)
	}
	return fmt.Sprintf("%dm%02ds", m, sec)
}

// Die prints an error to stderr and exits with code 1.
func Die(err error) {
	fmt.Fprintf(os.Stderr, "pomo: %v\n", err)
	os.Exit(1)
}
