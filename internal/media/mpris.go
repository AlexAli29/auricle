// Package media pauses and resumes desktop media players over MPRIS
// (org.mpris.MediaPlayer2.*) for ear-detection auto-pause.
package media

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"
)

const (
	mprisPrefix     = "org.mpris.MediaPlayer2."
	playerInterface = "org.mpris.MediaPlayer2.Player"
	playerPath      = dbus.ObjectPath("/org/mpris/MediaPlayer2")

	// perCallTimeout bounds every D-Bus call: a frozen player (SIGSTOPped
	// app still owning its bus name) must never wedge the daemon.
	perCallTimeout = 1500 * time.Millisecond
)

// Controller pauses/resumes MPRIS players and remembers which players *it*
// paused so auto-resume never restarts something the user paused themselves.
//
// The mutex only guards the paused list — never held across D-Bus calls.
type Controller struct {
	conn *dbus.Conn
	log  *slog.Logger

	mu     sync.Mutex
	paused []string // bus names paused by us, in pause order
}

// NewController connects to the session bus.
func NewController(log *slog.Logger) (*Controller, error) {
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		return nil, fmt.Errorf("connecting to session bus: %w", err)
	}
	return &Controller{conn: conn, log: log}, nil
}

// Close releases the bus connection.
func (c *Controller) Close() error { return c.conn.Close() }

// PauseAll pauses every currently playing MPRIS player and records them for
// a later Resume call.
func (c *Controller) PauseAll(ctx context.Context) {
	players, err := c.listPlayers(ctx)
	if err != nil {
		c.log.Warn("listing MPRIS players", "err", err)
		return
	}
	var pausedNow []string
	for _, name := range players {
		status, err := c.playbackStatus(ctx, name)
		if err != nil || status != "Playing" {
			continue
		}
		if err := c.callPlayer(ctx, name, "Pause"); err != nil {
			c.log.Warn("pausing player", "player", name, "err", err)
			continue
		}
		c.log.Info("paused media player", "player", name)
		pausedNow = append(pausedNow, name)
	}
	if len(pausedNow) == 0 {
		return
	}
	c.mu.Lock()
	c.paused = append(c.paused, pausedNow...)
	c.mu.Unlock()
}

// Resume restarts the players paused by the previous PauseAll, skipping any
// that started playing again (or disappeared) in the meantime.
func (c *Controller) Resume(ctx context.Context) {
	c.mu.Lock()
	paused := c.paused
	c.paused = nil
	c.mu.Unlock()
	for _, name := range paused {
		status, err := c.playbackStatus(ctx, name)
		if err != nil || status != "Paused" {
			continue
		}
		if err := c.callPlayer(ctx, name, "Play"); err != nil {
			c.log.Warn("resuming player", "player", name, "err", err)
			continue
		}
		c.log.Info("resumed media player", "player", name)
	}
}

// HasPausedPlayers reports whether an auto-resume would do anything.
func (c *Controller) HasPausedPlayers() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.paused) > 0
}

// ForgetPaused clears the auto-resume list (e.g. when the user starts
// playback manually while buds are out).
func (c *Controller) ForgetPaused() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.paused = nil
}

func (c *Controller) listPlayers(ctx context.Context) ([]string, error) {
	callCtx, cancel := context.WithTimeout(ctx, perCallTimeout)
	defer cancel()
	var names []string
	err := c.conn.BusObject().CallWithContext(callCtx,
		"org.freedesktop.DBus.ListNames", 0).Store(&names)
	if err != nil {
		return nil, err
	}
	var players []string
	for _, n := range names {
		if strings.HasPrefix(n, mprisPrefix) {
			players = append(players, n)
		}
	}
	return players, nil
}

func (c *Controller) callPlayer(ctx context.Context, name, method string) error {
	callCtx, cancel := context.WithTimeout(ctx, perCallTimeout)
	defer cancel()
	return c.conn.Object(name, playerPath).CallWithContext(
		callCtx, playerInterface+"."+method, 0).Err
}

func (c *Controller) playbackStatus(ctx context.Context, name string) (string, error) {
	callCtx, cancel := context.WithTimeout(ctx, perCallTimeout)
	defer cancel()
	var v dbus.Variant
	err := c.conn.Object(name, playerPath).CallWithContext(callCtx,
		"org.freedesktop.DBus.Properties.Get", 0,
		playerInterface, "PlaybackStatus").Store(&v)
	if err != nil {
		return "", err
	}
	s, _ := v.Value().(string)
	return s, nil
}
