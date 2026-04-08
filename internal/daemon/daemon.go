// Package daemon implements the pomo timer daemon.
package daemon

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net"
	"os"
	"sync"
	"time"

	"github.com/wakeupfern/pomo/internal/config"
	"github.com/wakeupfern/pomo/internal/history"
	"github.com/wakeupfern/pomo/internal/ipc"
	"github.com/wakeupfern/pomo/internal/notify"
	"github.com/wakeupfern/pomo/internal/runtime"
	"github.com/wakeupfern/pomo/internal/sound"
	"github.com/wakeupfern/pomo/internal/state"
)

// Daemon is the long-lived pomo process.
type Daemon struct {
	cfg      *config.Config // protected by mu
	paths    *runtime.Paths
	notifier notify.Sender

	mu          sync.Mutex
	phase       ipc.Phase
	mode        ipc.Mode
	startedAt   time.Time
	endsAt      time.Time
	pausedAt    time.Time
	paused      bool
	timerCancel context.CancelFunc // suspend-safe: polls wall-clock time

	stopCh   chan struct{}
	listener net.Listener
}

func New(cfg *config.Config, paths *runtime.Paths) *Daemon {
	socketPath := paths.Socket
	if cfg.Daemon.Socket != "" {
		socketPath = cfg.Daemon.Socket
	}
	p := *paths
	p.Socket = socketPath
	return &Daemon{
		cfg:    cfg,
		paths:  &p,
		phase:  ipc.PhaseIdle,
		stopCh: make(chan struct{}),
	}
}

// Run starts the daemon and blocks until stopped.
func Run(cfg *config.Config, paths *runtime.Paths) error {
	d := New(cfg, paths)

	logPath := paths.LogFile
	if cfg.Daemon.Log != "" {
		logPath = cfg.Daemon.Log
	}
	setupLogging(logPath)

	if err := runtime.EnsureDirs(paths); err != nil {
		return err
	}

	d.notifier = notify.NewSender(cfg.Notification.Backend, cfg.Notification.Urgency)
	defer d.notifier.Close()

	d.recoverState()

	ln, err := bindSocket(d.paths.Socket)
	if err != nil {
		return fmt.Errorf("daemon socket: %w", err)
	}
	d.listener = ln
	defer ln.Close()
	defer os.Remove(d.paths.Socket)

	d.persistState()
	log.Printf("[daemon] started, socket=%s", d.paths.Socket)
	return d.acceptLoop()
}

func (d *Daemon) Stop() {
	select {
	case <-d.stopCh:
	default:
		close(d.stopCh)
	}
	if d.listener != nil {
		_ = d.listener.Close()
	}
}

// ─── socket ──────────────────────────────────────────────────────────────────

func bindSocket(path string) (net.Listener, error) {
	if _, err := os.Stat(path); err == nil {
		conn, err := net.DialTimeout("unix", path, 200*time.Millisecond)
		if err == nil {
			conn.Close()
			return nil, fmt.Errorf("another pomo daemon is running at %s; run: pomo shutdown", path)
		}
		if removeErr := os.Remove(path); removeErr != nil {
			return nil, fmt.Errorf("remove stale socket: %w", removeErr)
		}
	}
	ln, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(path, 0o600); err != nil {
		_ = ln.Close()
		return nil, err
	}
	return ln, nil
}

func (d *Daemon) acceptLoop() error {
	for {
		conn, err := d.listener.Accept()
		if err != nil {
			select {
			case <-d.stopCh:
				log.Println("[daemon] shutting down")
				return nil
			default:
				return err
			}
		}
		go d.handleConn(conn)
	}
}

func (d *Daemon) handleConn(conn net.Conn) {
	defer conn.Close()
	var req ipc.Request
	if err := ipc.Recv(conn, &req); err != nil {
		_ = ipc.Send(conn, ipc.ErrResponse("read_error", err.Error()))
		return
	}
	resp := d.dispatch(req)
	_ = ipc.Send(conn, resp)
}

// ─── dispatch ────────────────────────────────────────────────────────────────

func (d *Daemon) dispatch(req ipc.Request) ipc.Response {
	d.mu.Lock()
	defer d.mu.Unlock()

	switch req.Cmd {
	case ipc.CmdStart:
		return d.cmdStart(req.Args)
	case ipc.CmdPause:
		return d.cmdPause()
	case ipc.CmdResume:
		return d.cmdResume()
	case ipc.CmdStop:
		return d.cmdStop()
	case ipc.CmdStatus:
		return d.cmdStatus()
	case ipc.CmdCycles:
		return d.cmdCycles()
	case ipc.CmdToday:
		return d.cmdToday()
	case ipc.CmdReload:
		return d.cmdReload()
	case ipc.CmdShutdown:
		return d.cmdShutdown()
	default:
		return ipc.ErrResponse("unknown_command", fmt.Sprintf("unknown command: %q", req.Cmd))
	}
}

// ─── commands ─────────────────────────────────────────────────────────────────

func (d *Daemon) cmdStart(args json.RawMessage) ipc.Response {
	if d.phase != ipc.PhaseIdle {
		return ipc.ErrResponse("busy", fmt.Sprintf("session already %s; stop it first", d.phase))
	}
	var a ipc.StartArgs
	if len(args) > 0 {
		if err := json.Unmarshal(args, &a); err != nil {
			return ipc.ErrResponse("bad_args", err.Error())
		}
	}
	if a.Mode == "" {
		a.Mode = ipc.ModeWork
	}

	dur := d.durationFor(a.Mode)
	now := time.Now()
	d.phase = ipc.PhaseRunning
	d.mode = a.Mode
	d.startedAt = now
	d.endsAt = now.Add(dur)
	d.paused = false

	// suspend-safe: schedule against absolute wall-clock time
	d.scheduleTimer(d.endsAt)
	d.persistState()

	if d.cfg.Notification.OnStart {
		go d.notifier.Send(startSummary(a.Mode, dur), "")
	}
	log.Printf("[daemon] started %s (%s)", a.Mode, dur)
	return d.statusResponse()
}

func (d *Daemon) cmdPause() ipc.Response {
	if d.phase != ipc.PhaseRunning {
		return ipc.ErrResponse("not_running", "no running session to pause")
	}
	d.cancelTimer()
	d.phase = ipc.PhasePaused
	d.pausedAt = time.Now()
	d.paused = true
	d.persistState()
	log.Printf("[daemon] paused %s", d.mode)
	return d.statusResponse()
}

func (d *Daemon) cmdResume() ipc.Response {
	if d.phase != ipc.PhasePaused {
		return ipc.ErrResponse("not_paused", "no paused session to resume")
	}
	// Extend end time by however long we were paused.
	d.endsAt = d.endsAt.Add(time.Since(d.pausedAt))
	d.phase = ipc.PhaseRunning
	d.paused = false
	d.pausedAt = time.Time{}
	d.scheduleTimer(d.endsAt)
	d.persistState()
	log.Printf("[daemon] resumed %s, ends at %s", d.mode, d.endsAt.Format(time.RFC3339))
	return d.statusResponse()
}

func (d *Daemon) cmdStop() ipc.Response {
	if d.phase == ipc.PhaseIdle {
		return ipc.ErrResponse("idle", "no active session")
	}
	elapsed := d.elapsedLocked()
	mode := d.mode
	dur := d.durationFor(mode)
	d.cancelTimer()
	d.resetLocked()
	go d.appendHistory(mode, dur, elapsed, false, true)
	log.Printf("[daemon] stopped %s after %s", mode, elapsed.Round(time.Second))
	return buildOkResponse(nil)
}

func (d *Daemon) cmdStatus() ipc.Response { return d.statusResponse() }

func (d *Daemon) cmdCycles() ipc.Response {
	n, err := history.CompletedWorkToday(d.paths.HistoryFile)
	if err != nil {
		return ipc.ErrResponse("history_error", err.Error())
	}
	resp, _ := ipc.OkResponse(ipc.CyclesData{CompletedToday: n})
	return resp
}

func (d *Daemon) cmdToday() ipc.Response {
	summary, err := history.SummaryToday(d.paths.HistoryFile)
	if err != nil {
		return ipc.ErrResponse("history_error", err.Error())
	}
	resp, _ := ipc.OkResponse(summary)
	return resp
}

func (d *Daemon) cmdReload() ipc.Response {
	cfg, err := config.Load(d.paths.ConfigFile)
	if err != nil {
		return ipc.ErrResponse("config_error", err.Error())
	}
	d.cfg = cfg
	// Refresh notifier with potentially new backend/urgency settings.
	d.notifier.Close()
	d.notifier = notify.NewSender(cfg.Notification.Backend, cfg.Notification.Urgency)
	log.Printf("[daemon] config reloaded from %s", d.paths.ConfigFile)
	return buildOkResponse(nil)
}

func (d *Daemon) cmdShutdown() ipc.Response {
	log.Println("[daemon] shutdown requested")
	go func() {
		time.Sleep(100 * time.Millisecond)
		d.Stop()
	}()
	return buildOkResponse(nil)
}

// ─── suspend-safe timer ───────────────────────────────────────────────────────

// scheduleTimer starts a goroutine that polls wall-clock time against endsAt.
// This survives OS suspend/resume because time.Now() reflects real time on wake.
func (d *Daemon) scheduleTimer(endsAt time.Time) {
	d.cancelTimer()
	ctx, cancel := context.WithCancel(context.Background())
	d.timerCancel = cancel
	go func() {
		ticker := time.NewTicker(500 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if !time.Now().Before(endsAt) {
					d.onTimerFired()
					return
				}
			}
		}
	}()
}

func (d *Daemon) cancelTimer() {
	if d.timerCancel != nil {
		d.timerCancel()
		d.timerCancel = nil
	}
}

func (d *Daemon) onTimerFired() {
	d.mu.Lock()
	if d.phase != ipc.PhaseRunning {
		d.mu.Unlock()
		return
	}
	elapsed := d.elapsedLocked()
	mode := d.mode
	dur := d.durationFor(mode)
	soundPath := d.cfg.Notification.Sound // capture under lock
	autoStart := d.cfg.Timer.AutoStartBreaks
	onFinish := d.cfg.Notification.OnFinish
	d.cancelTimer()
	d.resetLocked()
	d.mu.Unlock()

	if onFinish {
		go d.notifier.Send(finishSummary(mode), "")
	}
	go sound.Play(soundPath)
	go d.appendHistory(mode, dur, elapsed, true, false)
	log.Printf("[daemon] %s completed", mode)

	if mode == ipc.ModeWork && autoStart {
		time.Sleep(500 * time.Millisecond)
		d.dispatch(mustStartRequest(d.nextBreakMode()))
	}
}

// ─── helpers ─────────────────────────────────────────────────────────────────

func (d *Daemon) durationFor(mode ipc.Mode) time.Duration {
	switch mode {
	case ipc.ModeShortBreak:
		return d.cfg.Timer.ShortBreak.Duration
	case ipc.ModeLongBreak:
		return d.cfg.Timer.LongBreak.Duration
	default:
		return d.cfg.Timer.Work.Duration
	}
}

func (d *Daemon) nextBreakMode() ipc.Mode {
	n, _ := history.CompletedWorkToday(d.paths.HistoryFile)
	if d.cfg.Timer.CyclesBeforeLong > 0 && (n+1)%d.cfg.Timer.CyclesBeforeLong == 0 {
		return ipc.ModeLongBreak
	}
	return ipc.ModeShortBreak
}

func (d *Daemon) elapsedLocked() time.Duration {
	if d.startedAt.IsZero() {
		return 0
	}
	if d.paused {
		return d.pausedAt.Sub(d.startedAt)
	}
	return time.Since(d.startedAt)
}

func (d *Daemon) resetLocked() {
	d.phase = ipc.PhaseIdle
	d.mode = ""
	d.startedAt = time.Time{}
	d.endsAt = time.Time{}
	d.pausedAt = time.Time{}
	d.paused = false
	d.persistState()
}

func (d *Daemon) persistState() {
	snap := d.buildSnapshot()
	if err := state.Write(d.paths.StateFile, snap); err != nil {
		log.Printf("[daemon] state write: %v", err)
	}
}

func (d *Daemon) buildSnapshot() state.Snapshot {
	snap := state.Snapshot{Phase: d.phase, Mode: d.mode}
	if !d.startedAt.IsZero() {
		snap.StartedAt = d.startedAt.UTC().Format(time.RFC3339)
		snap.EndsAt = d.endsAt.UTC().Format(time.RFC3339)
		snap.DurationS = int64(d.durationFor(d.mode).Seconds())
		elapsed := d.elapsedLocked()
		snap.ElapsedS = int64(elapsed.Seconds())
		remaining := time.Until(d.endsAt)
		if d.paused {
			remaining = d.endsAt.Sub(d.pausedAt)
		}
		if remaining < 0 {
			remaining = 0
		}
		snap.RemainingS = int64(remaining.Seconds() + 0.5)
	}
	if d.paused && !d.pausedAt.IsZero() {
		snap.PausedAt = d.pausedAt.UTC().Format(time.RFC3339)
	}
	return snap
}

func (d *Daemon) statusResponse() ipc.Response {
	snap := d.buildSnapshot()
	data := ipc.StatusData{
		Mode:       snap.Mode,
		Phase:      snap.Phase,
		StartedAt:  snap.StartedAt,
		EndsAt:     snap.EndsAt,
		DurationS:  snap.DurationS,
		ElapsedS:   snap.ElapsedS,
		RemainingS: snap.RemainingS,
		PausedAt:   snap.PausedAt,
	}
	resp, _ := ipc.OkResponse(data)
	return resp
}

func (d *Daemon) appendHistory(mode ipc.Mode, planned, elapsed time.Duration, completed, interrupted bool) {
	e := history.Entry{
		Ts:          time.Now().UTC().Format(time.RFC3339),
		Mode:        mode,
		DurationS:   int64(planned.Seconds()),
		ElapsedS:    int64(elapsed.Seconds()),
		Completed:   completed,
		Interrupted: interrupted,
	}
	if err := history.Append(d.paths.HistoryFile, e); err != nil {
		log.Printf("[daemon] history append: %v", err)
	}
}

func (d *Daemon) recoverState() {
	snap, err := state.Read(d.paths.StateFile)
	if err != nil || snap.Phase == ipc.PhaseIdle || snap.Mode == "" {
		return
	}
	log.Printf("[daemon] recover: marking previous %s as interrupted", snap.Mode)
	e := history.Entry{
		Ts:          time.Now().UTC().Format(time.RFC3339),
		Mode:        snap.Mode,
		DurationS:   snap.DurationS,
		ElapsedS:    snap.ElapsedS,
		Completed:   false,
		Interrupted: true,
	}
	_ = history.Append(d.paths.HistoryFile, e)
}

// ─── notification text ────────────────────────────────────────────────────────

func startSummary(mode ipc.Mode, dur time.Duration) string {
	mins := int(dur.Minutes())
	switch mode {
	case ipc.ModeWork:
		return fmt.Sprintf("🍅 Work session started — %d min", mins)
	case ipc.ModeShortBreak:
		return fmt.Sprintf("☕ Break started — %d min", mins)
	case ipc.ModeLongBreak:
		return fmt.Sprintf("🌿 Long break started — %d min", mins)
	}
	return "pomo started"
}

func finishSummary(mode ipc.Mode) string {
	switch mode {
	case ipc.ModeWork:
		return "👨‍🍳 Work session complete"
	case ipc.ModeShortBreak:
		return "👨‍🍳 Break complete"
	case ipc.ModeLongBreak:
		return "👨‍🍳 Long break complete"
	}
	return "pomo finished"
}

// ─── misc ─────────────────────────────────────────────────────────────────────

func buildOkResponse(data any) ipc.Response {
	if data == nil {
		return ipc.Response{Version: ipc.ProtocolVersion, Ok: true}
	}
	resp, _ := ipc.OkResponse(data)
	return resp
}

func mustStartRequest(mode ipc.Mode) ipc.Request {
	req, _ := ipc.NewRequestWithArgs(ipc.CmdStart, ipc.StartArgs{Mode: mode})
	return req
}

func setupLogging(path string) {
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o640)
	if err != nil {
		log.Printf("[daemon] cannot open log %s: %v; using stderr", path, err)
		return
	}
	log.SetOutput(f)
	log.SetFlags(log.Ldate | log.Ltime | log.Lmicroseconds)
}
