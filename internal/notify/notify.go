// Package notify sends desktop notifications via the freedesktop DBus interface.
// It uses a direct DBus call (no notify-send subprocess) for speed and portability.
package notify

import (
	"fmt"
	"log"

	"github.com/godbus/dbus/v5"
)

const (
	dbusService   = "org.freedesktop.Notifications"
	dbusPath      = "/org/freedesktop/Notifications"
	dbusInterface = "org.freedesktop.Notifications"
)

// Urgency maps to the freedesktop notification urgency hint.
type Urgency byte

const (
	UrgencyLow      Urgency = 0
	UrgencyNormal   Urgency = 1
	UrgencyCritical Urgency = 2
)

// ParseUrgency converts a config string to a Urgency value.
func ParseUrgency(s string) Urgency {
	switch s {
	case "low":
		return UrgencyLow
	case "critical":
		return UrgencyCritical
	default:
		return UrgencyNormal
	}
}

// Notifier sends desktop notifications.
type Notifier struct {
	appName string
	urgency Urgency
	conn    *dbus.Conn
}

// New connects to the session DBus and returns a Notifier.
// Returns an error if DBus is unavailable (e.g., headless session).
func New(urgency Urgency) (*Notifier, error) {
	conn, err := dbus.SessionBus()
	if err != nil {
		return nil, fmt.Errorf("dbus session: %w", err)
	}
	return &Notifier{appName: "pomo", urgency: urgency, conn: conn}, nil
}

// Send dispatches a notification with a summary and optional body text.
// Errors are logged but never fatal — notification failure must not stop the timer.
func (n *Notifier) Send(summary, body string) {
	if n == nil {
		return
	}
	hints := map[string]dbus.Variant{
		"urgency": dbus.MakeVariant(byte(n.urgency)),
	}
	obj := n.conn.Object(dbusService, dbusPath)
	call := obj.Call(
		dbusInterface+".Notify",
		0,
		n.appName,    // app_name
		uint32(0),    // replaces_id (0 = new notification)
		"",           // app_icon
		summary,      // summary
		body,         // body
		[]string{},   // actions
		hints,        // hints
		int32(-1),    // expire_timeout (-1 = server default)
	)
	if call.Err != nil {
		log.Printf("[notify] send failed: %v", call.Err)
	}
}

// Close releases the DBus connection.
func (n *Notifier) Close() {
	if n != nil && n.conn != nil {
		_ = n.conn.Close()
	}
}

// NopNotifier returns a no-op notifier that satisfies the same interface but sends nothing.
// Used when backend = "none" or DBus is unavailable.
type NopNotifier struct{}

func (NopNotifier) Send(_, _ string) {}
func (NopNotifier) Close()           {}

// Sender is the minimal interface used by the daemon.
type Sender interface {
	Send(summary, body string)
	Close()
}

// NewSender returns an appropriate Sender based on the backend config string.
// Falls back to NopNotifier if DBus cannot be connected.
func NewSender(backend, urgency string) Sender {
	if backend == "none" {
		return NopNotifier{}
	}
	n, err := New(ParseUrgency(urgency))
	if err != nil {
		log.Printf("[notify] DBus unavailable, notifications disabled: %v", err)
		return NopNotifier{}
	}
	return n
}
