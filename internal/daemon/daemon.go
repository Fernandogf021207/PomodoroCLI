// Package daemon implements the pomo timer daemon.
//
// The daemon binds a Unix domain socket, accepts client connections,
// runs the timer state machine, persists state snapshots, appends history,
// and sends desktop notifications on session completion.
package daemon

import (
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
	cfg      *config.Config
	paths    *runtime.Paths
	notifier notify.Sender

	mu       sync.Mutex // protects all timer fields below
	phase    ipc.Phase
	mode     ipc.Mode
	startedAt time.Time
	endsAt    time.Time
	pausedAt  time.Time
	paused    bool
	timer     *time.Timer

	stopCh   chan struct{}
	listener net.Listener
}

// New constructs a daemon with the given config and resolved paths.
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

// Run starts the daemon: sets up logging, ensures dirs, binds socket,
// marks any in-progress session as interrupted, and enters the accept loop.
// It blocks until Stop() is called or a fatal error occurs.
func Run(cfg *config.Config, paths *runtime.Paths) error {
	d := New(cfg, paths)

	// Configure logging.
	logPath := paths.LogFile
	if cfg.Daemon.Log != "" {
		logPath = cfg.Daemon.Log
	}
	if err := setupLogging(logPath); err != nil {
		return fmt.Errorf("daemon logging: %w", err)
	}

	// Ensure all XDG dirs exist.
	if err := runtime.EnsureDirs(paths); err != nil {
		return err
	}

	// Notifications.
	d.notifier = notify.NewSender(cfg.Notification.Backend, cfg.Notification.Urgency)
	defer d.notifier.Close()

	// On startup, mark any previous in-progress session as interrupted.
	d.recoverState()

	// Bind the socket.
	ln, err := bindSocket(d.paths.Socket)
	if err != nil {
		return fmt.Errorf("daemon socket: %w", err)
	}
	d.listener = ln
	defer ln.Close()
	defer os.Remove(d.paths.Socket)

	// Write idle state immediately so status works right away.
	d.persistState()

	log.Printf("[daemon] started, socket=%s", d.paths.Socket)

	return d.acceptLoop()
}

// Stop signals the daemon to shut down.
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

// bindSocket removes a stale socket file if present and listens on path.
func bindSocket(path string) (net.Listener, error) {
	// Remove stale socket if it exists and is not in use.
	if _, err := os.Stat(path); err == nil {
		// Attempt a quick connect: if another daemon is alive, refuse to start.
		conn, err := net.DialTimeout("unix", path, 200*time.Millisecond)
		if err == nil {
			conn.Close()
			return nil, fmt.Errorf(
				"another pomo daemon is already running at %s; stop it first with: pomo shutdown",
				path,
			)
		}
		// Stale socket — remove it.
		if removeErr := os.Remove(path); removeErr != nil {
			return nil, fmt.Errorf("remove stale socket: %w", removeErr)
		}
	}

	ln, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	// Restrict permissions: only owner can connect.
	if err := os.Chmod(path, 0o600); err != nil {
		_ = ln.Close()
		return nil, err
	}
	return ln, nil
}

// acceptLoop accepts client connections until the daemon is stopped.
func (d *Daemon) acceptLoop() error {
	for {
		conn, err := d.listener.Accept()
		if err != nil {
			select {
			case <-d.stopCh:
				log.Println("[daemon] shutting down")
				return nil
			default:
				log.Printf("[daemon] accept error: %v", err)
				return err
			}
		}
		go d.handleConn(conn)
	}
}

// handleConn reads one request, dispatches it, and writes the response.
func (d *Daemon) handleConn(conn net.Conn) {
	defer conn.Close()

	var req ipc.Request
	if err := ipc.Recv(conn, &req); err != nil {
		log.Printf("[daemon] read request: %v", err)
		_ = ipc.Send(conn, ipc.ErrResponse("read_error", err.Error()))
		return
	}

	resp := d.dispatch(req)
	if err := ipc.Send(conn, resp); err != nil {
		log.Printf("[daemon] send response: %v", err)
	}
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
	case ipc.CmdShutdown:
		return d.cmdShutdown()
	default:
		return ipc.ErrResponse("unknown_command", fmt.Sprintf("unknown command: %q", req.Cmd))
	}
}

// ─── commands ─────────────────────────────────────────────────────────────────

func (d *Daemon) cmdStart(args json.RawMessage) ipc.Response {
	if d.phase != ipc.PhaseIdle {
		return ipc.ErrResponse("busy", fmt.Sprintf("session already %s; stop or pause it first", d.phase))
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

	// Schedule the timer.
	d.scheduleTimer(dur)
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

	now := time.Now()
	if d.timer != nil {
		d.timer.Stop()
	}
	d.phase = ipc.PhasePaused
	d.pausedAt = now
	d.paused = true
	d.persistState()

	log.Printf("[daemon] paused %s at %s", d.mode, now.Format(time.RFC3339))
	return d.statusResponse()
}

func (d *Daemon) cmdResume() ipc.Response {
	if d.phase != ipc.PhasePaused {
		return ipc.ErrResponse("not_paused", "no paused session to resume")
	}

	paused := time.Since(d.pausedAt)
	// Extend endsAt by the time we were paused.
	d.endsAt = d.endsAt.Add(paused)

	remaining := time.Until(d.endsAt)
	if remaining <= 0 {
		// Edge case: paused so long that the theoretical end has passed.
		remaining = time.Second
	}

	d.scheduleTimer(remaining)
	d.phase = ipc.PhaseRunning
	d.paused = false
	d.pausedAt = time.Time{}
	d.persistState()

	log.Printf("[daemon] resumed %s, remaining=%s", d.mode, remaining.Round(time.Second))
	return d.statusResponse()
}

func (d *Daemon) cmdStop() ipc.Response {
	if d.phase == ipc.PhaseIdle {
		return ipc.ErrResponse("idle", "no active session")
	}

	elapsed := d.elapsedLocked()
	mode := d.mode

	if d.timer != nil {
		d.timer.Stop()
	}
	d.resetLocked()

	go d.appendHistory(mode, d.cfg.Timer.Work.Duration, elapsed, false, true)

	log.Printf("[daemon] stopped %s after %s", mode, elapsed.Round(time.Second))
	return buildOkResponse(nil)
}

func (d *Daemon) cmdStatus() ipc.Response {
	return d.statusResponse()
}

func (d *Daemon) cmdCycles() ipc.Response {
	n, err := history.CompletedWorkToday(d.paths.HistoryFile)
	if err != nil {
		return ipc.ErrResponse("history_error", err.Error())
	}
	resp, err := ipc.OkResponse(ipc.CyclesData{CompletedToday: n})
	if err != nil {
		return ipc.ErrResponse("encode_error", err.Error())
	}
	return resp
}

func (d *Daemon) cmdToday() ipc.Response {
	summary, err := history.SummaryToday(d.paths.HistoryFile)
	if err != nil {
		return ipc.ErrResponse("history_error", err.Error())
	}
	resp, err := ipc.OkResponse(summary)
	if err != nil {
		return ipc.ErrResponse("encode_error", err.Error())
	}
	return resp
}

func (d *Daemon) cmdShutdown() ipc.Response {
	log.Println("[daemon] shutdown requested by client")
	go func() {
		time.Sleep(100 * time.Millisecond)
		d.Stop()
	}()
	return buildOkResponse(nil)
}

// ─── timer ────────────────────────────────────────────────────────────────────

func (d *Daemon) scheduleTimer(dur time.Duration) {
	if d.timer != nil {
		d.timer.Stop()
	}
	d.timer = time.AfterFunc(dur, d.onTimerFired)
}

// onTimerFired is called by the timer goroutine when the countdown completes.
func (d *Daemon) onTimerFired() {
	d.mu.Lock()

	// Guard against spurious fires after stop/pause.
	if d.phase != ipc.PhaseRunning {
		d.mu.Unlock()
		return
	}

	elapsed := d.elapsedLocked()
	plannedDur := d.durationFor(d.mode)
	mode := d.mode

	d.resetLocked()
	d.mu.Unlock()

	// Notifications and history writes happen outside the lock.
	go d.notifier.Send(finishSummary(mode), "")
	go sound.Play(d.cfg.Notification.Sound)
	go d.appendHistory(mode, plannedDur, elapsed, true, false)

	log.Printf("[daemon] %s completed (%s)", mode, elapsed.Round(time.Second))

	// Auto-start break if configured.
	if mode == ipc.ModeWork && d.cfg.Timer.AutoStartBreaks {
		d.mu.Lock()
		nextMode := d.nextBreakMode()
		d.mu.Unlock()
		time.Sleep(500 * time.Millisecond) // small gap between sessions
		d.dispatch(mustStartRequest(nextMode))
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

// nextBreakMode determines whether the next break should be long or short
// based on completed work cycles today.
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
	d.timer = nil
	d.persistState()
}

func (d *Daemon) persistState() {
	snap := d.buildSnapshot()
	if err := state.Write(d.paths.StateFile, snap); err != nil {
		log.Printf("[daemon] state write: %v", err)
	}
}

func (d *Daemon) buildSnapshot() state.Snapshot {
	snap := state.Snapshot{
		Phase: d.phase,
		Mode:  d.mode,
	}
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
		snap.RemainingS = int64(remaining.Seconds())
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
	resp, err := ipc.OkResponse(data)
	if err != nil {
		return ipc.ErrResponse("encode_error", err.Error())
	}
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

// recoverState reads state.json, and if the last session was in-progress,
// marks it as interrupted in history and resets to idle.
func (d *Daemon) recoverState() {
	snap, err := state.Read(d.paths.StateFile)
	if err != nil {
		log.Printf("[daemon] recover: read state: %v", err)
		return
	}
	if snap.Phase == ipc.PhaseIdle || snap.Mode == "" {
		return
	}

	log.Printf("[daemon] recover: marking previous %s session as interrupted", snap.Mode)
	e := history.Entry{
		Ts:          time.Now().UTC().Format(time.RFC3339),
		Mode:        snap.Mode,
		DurationS:   snap.DurationS,
		ElapsedS:    snap.ElapsedS,
		Completed:   false,
		Interrupted: true,
	}
	if err := history.Append(d.paths.HistoryFile, e); err != nil {
		log.Printf("[daemon] recover: history append: %v", err)
	}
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
		return "✅ Work session complete"
	case ipc.ModeShortBreak:
		return "⏰ Break complete"
	case ipc.ModeLongBreak:
		return "⏰ Long break complete"
	}
	return "pomo finished"
}

// ─── misc ─────────────────────────────────────────────────────────────────────

func buildOkResponse(data any) ipc.Response {
	if data == nil {
		return ipc.Response{Version: ipc.ProtocolVersion, Ok: true}
	}
	resp, err := ipc.OkResponse(data)
	if err != nil {
		return ipc.ErrResponse("encode_error", err.Error())
	}
	return resp
}

func mustStartRequest(mode ipc.Mode) ipc.Request {
	req, _ := ipc.NewRequestWithArgs(ipc.CmdStart, ipc.StartArgs{Mode: mode})
	return req
}

func setupLogging(path string) error {
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o640)
	if err != nil {
		// If we can't open the log file, fall through to stdout logging.
		log.Printf("[daemon] cannot open log file %s: %v; writing to stderr", path, err)
		return nil
	}
	log.SetOutput(f)
	log.SetFlags(log.Ldate | log.Ltime | log.Lmicroseconds)
	return nil
}
