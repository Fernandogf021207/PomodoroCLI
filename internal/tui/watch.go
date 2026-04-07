// Package tui provides the live-updating terminal UI for pomo watch.
package tui

import (
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/wakeupfern/pomo/internal/ipc"
)

const (
	barWidth        = 42
	numDisplayLines = 4
)

// rgb is a true-color (24-bit) terminal color.
type rgb struct{ r, g, b uint8 }

// Color palettes.
var (
	workStart  = rgb{91, 33, 182}   // deep purple
	workEnd    = rgb{217, 70, 239}  // fuchsia

	breakStart = rgb{8, 145, 178}   // teal
	breakEnd   = rgb{52, 211, 153}  // emerald

	longStart = rgb{16, 185, 129}   // green
	longEnd   = rgb{6, 214, 160}    // mint

	emptyFg = rgb{50, 50, 68}       // dark gray unfilled
)

// Watch renders a live Pomodoro status display, updating every second.
// Blocks until the user presses Ctrl+C or the process receives SIGTERM.
func Watch(socketPath string) error {
	fmt.Print("\033[?25l") // hide cursor
	defer fmt.Print("\033[?25h\033[0m\n")

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	defer signal.Reset(os.Interrupt, syscall.SIGTERM)

	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()

	first := true
	for {
		select {
		case <-sigCh:
			return nil
		case <-ticker.C:
			frame := fetchAndRender(socketPath)
			if !first {
				// Move cursor back up to overwrite previous frame.
				fmt.Printf("\033[%dA", numDisplayLines)
			}
			first = false
			fmt.Print(frame)
		}
	}
}

func fetchAndRender(socketPath string) string {
	conn, err := net.DialTimeout("unix", socketPath, time.Second)
	var data ipc.StatusData
	if err == nil {
		defer conn.Close()
		req := ipc.NewRequest(ipc.CmdStatus)
		var resp ipc.Response
		if e := ipc.Send(conn, req); e == nil {
			if e2 := ipc.Recv(conn, &resp); e2 == nil && resp.Ok {
				_ = json.Unmarshal(resp.Data, &data)
			}
		}
	}
	return renderFrame(data, err)
}

// renderFrame produces exactly numDisplayLines lines of ANSI output.
func renderFrame(d ipc.StatusData, connErr error) string {
	var b strings.Builder

	if connErr != nil {
		writeLine(&b, "  \033[38;2;239;68;68m✗  daemon not running\033[0m")
		writeLine(&b, "  \033[2mrun: pomo daemon  (or)  systemctl --user start pomo\033[0m")
		writeLine(&b, "")
		writeLine(&b, "")
		return b.String()
	}

	switch d.Phase {
	case ipc.PhaseIdle, "":
		writeLine(&b, "  \033[38;2;120;120;160m◌  idle — ready to focus\033[0m")
		writeLine(&b, "  \033[2mpomo start [work|break|long]\033[0m")
		writeLine(&b, "")
		writeLine(&b, "")

	case ipc.PhaseRunning:
		emoji, label, clr := modeStyle(d.Mode)
		writeLine(&b, fmt.Sprintf("  %s  %s%s\033[0m", emoji, clr, label))
		writeLine(&b, fmt.Sprintf("  \033[38;2;148;163;184m%s\033[0m — \033[1m%s remaining\033[0m",
			endsAtLabel(d.EndsAt), fmtSecs(d.RemainingS)))
		pct, bar := buildBar(d.ElapsedS, d.DurationS, d.Mode)
		writeLine(&b, fmt.Sprintf("  %s  \033[1m%3d%%\033[0m", bar, pct))
		writeLine(&b, "")

	case ipc.PhasePaused:
		_, label, clr := modeStyle(d.Mode)
		writeLine(&b, fmt.Sprintf("  ⏸   %s%s \033[2m(paused)\033[0m", clr, label))
		writeLine(&b, fmt.Sprintf("  \033[38;2;148;163;184mpaused at %s\033[0m — \033[1m%s remaining\033[0m",
			pausedAtLabel(d.PausedAt), fmtSecs(d.RemainingS)))
		pct, bar := buildBar(d.ElapsedS, d.DurationS, d.Mode)
		writeLine(&b, fmt.Sprintf("  %s  \033[1m%3d%%\033[0m", bar, pct))
		writeLine(&b, "")
	}

	return b.String()
}

// writeLine writes a line with a leading line-clear escape so redrawing is clean.
func writeLine(b *strings.Builder, text string) {
	b.WriteString("\r\033[K")
	b.WriteString(text)
	b.WriteByte('\n')
}

// buildBar returns percent complete and a gradient progress bar string.
func buildBar(elapsedS, durationS int64, mode ipc.Mode) (int, string) {
	progress := 0.0
	if durationS > 0 {
		progress = float64(elapsedS) / float64(durationS)
		if progress > 1 {
			progress = 1
		}
	}
	pct := int(progress * 100)
	filled := int(progress * float64(barWidth))

	c1, c2 := paletteFor(mode)
	var b strings.Builder
	for i := 0; i < barWidth; i++ {
		if i < filled {
			t := 0.0
			if barWidth > 1 {
				t = float64(i) / float64(barWidth-1)
			}
			c := lerpRGB(c1, c2, t)
			fmt.Fprintf(&b, "\033[38;2;%d;%d;%dm█", c.r, c.g, c.b)
		} else {
			fmt.Fprintf(&b, "\033[38;2;%d;%d;%dm░", emptyFg.r, emptyFg.g, emptyFg.b)
		}
	}
	b.WriteString("\033[0m")
	return pct, b.String()
}

func lerpRGB(a, b rgb, t float64) rgb {
	return rgb{
		r: uint8(float64(a.r) + float64(int(b.r)-int(a.r))*t),
		g: uint8(float64(a.g) + float64(int(b.g)-int(a.g))*t),
		b: uint8(float64(a.b) + float64(int(b.b)-int(a.b))*t),
	}
}

func paletteFor(mode ipc.Mode) (rgb, rgb) {
	switch mode {
	case ipc.ModeShortBreak:
		return breakStart, breakEnd
	case ipc.ModeLongBreak:
		return longStart, longEnd
	default:
		return workStart, workEnd
	}
}

func modeStyle(mode ipc.Mode) (emoji, label, ansiColor string) {
	switch mode {
	case ipc.ModeWork:
		return "🍅", "we are working", "\033[38;2;134;239;172m\033[1m"
	case ipc.ModeShortBreak:
		return "☕", "short break", "\033[38;2;103;232;249m\033[1m"
	case ipc.ModeLongBreak:
		return "🌿", "long break", "\033[38;2;110;231;183m\033[1m"
	}
	return "◌", "idle", "\033[0m"
}

func endsAtLabel(endsAt string) string {
	if endsAt == "" {
		return ""
	}
	t, err := time.Parse(time.RFC3339, endsAt)
	if err != nil {
		return ""
	}
	return "ends at " + t.Local().Format("3:04 PM")
}

func pausedAtLabel(pausedAt string) string {
	if pausedAt == "" {
		return ""
	}
	t, err := time.Parse(time.RFC3339, pausedAt)
	if err != nil {
		return ""
	}
	return t.Local().Format("3:04 PM")
}

func fmtSecs(s int64) string {
	d := time.Duration(s) * time.Second
	h := int(d.Hours())
	m := int(d.Minutes()) % 60
	sec := int(d.Seconds()) % 60
	if h > 0 {
		return fmt.Sprintf("%dh%02dm%02ds", h, m, sec)
	}
	return fmt.Sprintf("%dm%02ds", m, sec)
}
