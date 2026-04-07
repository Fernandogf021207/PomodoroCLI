// Package ipc defines the request/response protocol used between pomo client and daemon.
// Transport is newline-delimited JSON over a Unix stream socket.
package ipc

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net"
	"time"
)

const ProtocolVersion = 1

// Mode represents a timer session type.
type Mode string

const (
	ModeWork       Mode = "work"
	ModeShortBreak Mode = "short_break"
	ModeLongBreak  Mode = "long_break"
)

// Phase represents the current timer state.
type Phase string

const (
	PhaseIdle    Phase = "idle"
	PhaseRunning Phase = "running"
	PhasePaused  Phase = "paused"
)

// Command names.
const (
	CmdStart    = "start"
	CmdPause    = "pause"
	CmdResume   = "resume"
	CmdStop     = "stop"
	CmdStatus   = "status"
	CmdCycles   = "cycles"
	CmdToday    = "today"
	CmdShutdown = "shutdown"
	CmdReload   = "reload"
)

// Request is sent from the CLI client to the daemon.
type Request struct {
	Version int             `json:"version"`
	Cmd     string          `json:"cmd"`
	Args    json.RawMessage `json:"args,omitempty"`
}

// Response is sent from the daemon back to the client.
type Response struct {
	Version int             `json:"version"`
	Ok      bool            `json:"ok"`
	Data    json.RawMessage `json:"data,omitempty"`
	Error   *ErrorPayload   `json:"error,omitempty"`
}

// ErrorPayload carries structured error information.
type ErrorPayload struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// StartArgs are the arguments for the "start" command.
type StartArgs struct {
	Mode Mode `json:"mode"`
}

// StatusData is returned by the "status" command.
type StatusData struct {
	Mode      Mode   `json:"mode"`
	Phase     Phase  `json:"phase"`
	StartedAt string `json:"started_at,omitempty"` // RFC3339
	EndsAt    string `json:"ends_at,omitempty"`    // RFC3339
	DurationS int64  `json:"duration_s"`
	ElapsedS  int64  `json:"elapsed_s"`
	RemainingS int64 `json:"remaining_s"`
	PausedAt  string `json:"paused_at,omitempty"` // RFC3339
}

// CyclesData is returned by the "cycles" command.
type CyclesData struct {
	CompletedToday int `json:"completed_today"`
}

// TodayEntry is one session in the today summary.
type TodayEntry struct {
	Ts          string `json:"ts"`
	Mode        Mode   `json:"mode"`
	DurationS   int64  `json:"duration_s"`
	Completed   bool   `json:"completed"`
	Interrupted bool   `json:"interrupted"`
}

// TodayData is returned by the "today" command.
type TodayData struct {
	Entries        []TodayEntry `json:"entries"`
	CompletedWork  int          `json:"completed_work"`
	TotalWorkS     int64        `json:"total_work_s"`
	TotalBreakS    int64        `json:"total_break_s"`
}

// -------------------------------- helpers --------------------------------

// NewRequest builds a request for commands with no args.
func NewRequest(cmd string) Request {
	return Request{Version: ProtocolVersion, Cmd: cmd}
}

// NewRequestWithArgs builds a request with a typed args payload.
func NewRequestWithArgs(cmd string, args any) (Request, error) {
	b, err := json.Marshal(args)
	if err != nil {
		return Request{}, err
	}
	return Request{Version: ProtocolVersion, Cmd: cmd, Args: b}, nil
}

// OkResponse builds a success response with a typed data payload.
func OkResponse(data any) (Response, error) {
	b, err := json.Marshal(data)
	if err != nil {
		return Response{}, err
	}
	return Response{Version: ProtocolVersion, Ok: true, Data: b}, nil
}

// ErrResponse builds an error response.
func ErrResponse(code, message string) Response {
	return Response{
		Version: ProtocolVersion,
		Ok:      false,
		Error:   &ErrorPayload{Code: code, Message: message},
	}
}

// -------------------------------- codec --------------------------------

// Send encodes v as JSON and writes it followed by a newline to conn.
func Send(conn net.Conn, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Errorf("ipc encode: %w", err)
	}
	b = append(b, '\n')
	if err := conn.SetWriteDeadline(time.Now().Add(5 * time.Second)); err != nil {
		return err
	}
	_, err = conn.Write(b)
	return err
}

// Recv reads one newline-terminated JSON line from conn and decodes it into v.
func Recv(conn net.Conn, v any) error {
	if err := conn.SetReadDeadline(time.Now().Add(10 * time.Second)); err != nil {
		return err
	}
	scanner := bufio.NewScanner(conn)
	if !scanner.Scan() {
		if err := scanner.Err(); err != nil {
			return fmt.Errorf("ipc read: %w", err)
		}
		return fmt.Errorf("ipc read: connection closed")
	}
	return json.Unmarshal(scanner.Bytes(), v)
}
