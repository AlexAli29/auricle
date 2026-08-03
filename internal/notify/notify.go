// Package notify sends desktop notifications via org.freedesktop.Notifications.
package notify

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"

	"github.com/AlexAli29/auricle/internal/branding"
)

const (
	notifyBus       = "org.freedesktop.Notifications"
	notifyPath      = dbus.ObjectPath("/org/freedesktop/Notifications")
	notifyInterface = "org.freedesktop.Notifications"
)

// Notifier sends desktop notifications. Notifications with the same Tag
// replace each other (e.g. repeated low-battery warnings).
type Notifier struct {
	conn *dbus.Conn
	log  *slog.Logger

	mu   sync.Mutex
	tags map[string]uint32 // tag -> last notification id
}

// New connects to the session bus.
func New(log *slog.Logger) (*Notifier, error) {
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		return nil, fmt.Errorf("connecting to session bus: %w", err)
	}
	return &Notifier{conn: conn, log: log, tags: make(map[string]uint32)}, nil
}

// Close releases the bus connection.
func (n *Notifier) Close() error { return n.conn.Close() }

// Send shows a notification. tag groups replacements; empty tag means a new
// notification every time. icon is a themed icon name; empty uses the app icon.
// The call is bounded: a hung notification server must not stall callers
// (Send runs on the AAP event path).
func (n *Notifier) Send(ctx context.Context, tag, summary, body, icon string) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	if icon == "" {
		icon = branding.AppID
	}
	n.mu.Lock()
	replaces := n.tags[tag]
	n.mu.Unlock()

	hints := map[string]dbus.Variant{
		"desktop-entry": dbus.MakeVariant(branding.AppID),
	}
	var id uint32
	call := n.conn.Object(notifyBus, notifyPath).CallWithContext(ctx,
		notifyInterface+".Notify", 0,
		branding.ProductName, // app name
		replaces,             // replaces id
		icon,
		summary,
		body,
		[]string{}, // actions
		hints,
		int32(-1), // server-default expiry
	)
	if call.Err != nil {
		n.log.Warn("sending notification", "err", call.Err)
		return
	}
	if err := call.Store(&id); err != nil {
		return
	}
	if tag != "" {
		n.mu.Lock()
		n.tags[tag] = id
		n.mu.Unlock()
	}
}
