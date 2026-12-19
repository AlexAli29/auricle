// Package desktop runs the per-session, opt-in HUD and profile automation.
package desktop

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os/exec"
	"strings"
	"sync/atomic"
	"time"

	"github.com/AlexAli29/auricle/internal/branding"
	"github.com/AlexAli29/auricle/internal/ipc"
	"github.com/godbus/dbus/v5"
)

type snapshot map[string]ipc.DeviceState

func connected(state ipc.FullState) snapshot {
	result := snapshot{}
	for _, d := range state.Devices {
		addr, err := net.ParseMAC(d.Address)
		if err != nil || len(addr) != 6 || !d.Paired || !d.Connected {
			continue
		}
		d.Address = strings.ToUpper(addr.String())
		result[d.Address] = d
	}
	return result
}

// Keep the popup's transport observations separate from the command snapshot.
func visible(state ipc.FullState) snapshot {
	items := connected(state)
	for _, intro := range state.Introductions {
		addr, err := net.ParseMAC(intro.Address)
		if err != nil || len(addr) != 6 || intro.ModelID == "" {
			continue
		}
		key := strings.ToUpper(addr.String())
		if _, ok := items[key]; !ok {
			items[key] = ipc.DeviceState{Address: key, ModelID: intro.ModelID, Name: intro.Name, Connecting: true}
		}
	}
	return items
}

func pairedOnly(items snapshot) snapshot {
	if items == nil {
		return nil
	}
	result := snapshot{}
	for key, d := range items {
		if d.Paired && d.Connected {
			result[key] = d
		}
	}
	return result
}

type message struct {
	Event string          `json:"event"`
	Data  json.RawMessage `json:"data"`
	ID    int64           `json:"id"`
	Error *ipc.Error      `json:"error"`
}

func readMessages(ctx context.Context, handle func(net.Conn, message) (bool, error)) error {
	conn, err := (&net.Dialer{Timeout: 2 * time.Second}).DialContext(ctx, "unix", ipc.SocketPath())
	if err != nil {
		return err
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	scanner := bufio.NewScanner(conn)
	scanner.Buffer(make([]byte, 16384), 1<<20)
	for scanner.Scan() {
		var m message
		if err := json.Unmarshal(scanner.Bytes(), &m); err != nil {
			return err
		}
		done, err := handle(conn, m)
		if done || err != nil {
			return err
		}
	}
	if err := scanner.Err(); err != nil {
		return err
	}
	return io.EOF
}

// A short-lived command checks the fresh daemon snapshot before a write.
// Never replay a request on a new daemon connection.
func command(parent context.Context, method string, params map[string]string) error {
	ctx, cancel := context.WithTimeout(parent, 3*time.Second)
	defer cancel()
	sent := false
	return readMessages(ctx, func(conn net.Conn, m message) (bool, error) {
		if !sent && m.Event == "state" {
			var state ipc.FullState
			if err := json.Unmarshal(m.Data, &state); err != nil {
				return false, err
			}
			if _, ok := connected(state)[params["address"]]; !ok {
				return false, errors.New("device is offline")
			}
			raw, err := json.Marshal(params)
			if err != nil {
				return false, err
			}
			sent = true
			return false, json.NewEncoder(conn).Encode(ipc.Request{ID: 1, Method: method, Params: raw})
		}
		if m.ID != 1 {
			return false, nil
		}
		if m.Error != nil {
			return true, fmt.Errorf("%s: %s", m.Error.Code, m.Error.Message)
		}
		return true, nil
	})
}

func watchDaemon(ctx context.Context, updates chan<- snapshot) {
	delay := time.Second
	for ctx.Err() == nil {
		err := readMessages(ctx, func(_ net.Conn, m message) (bool, error) {
			if m.Event != "state" {
				return false, nil
			}
			var state ipc.FullState
			if err := json.Unmarshal(m.Data, &state); err != nil {
				return false, err
			}
			delay = time.Second
			select {
			case updates <- visible(state):
				return false, nil
			case <-ctx.Done():
				return true, ctx.Err()
			}
		})
		if ctx.Err() != nil {
			return
		}
		slog.Warn("lost auricled connection", "err", err, "retry", delay)
		select {
		case updates <- nil:
		case <-ctx.Done():
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
		delay = min(delay*2, 30*time.Second)
	}
}

type agent struct {
	ctx     context.Context
	desktop string
	state   atomic.Pointer[snapshot]
	visible atomic.Pointer[snapshot]
}

// Run owns a single D-Bus name and follows auricled across service restarts.
func Run(parent context.Context) error {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	bus, err := dbus.ConnectSessionBus()
	if err != nil {
		return err
	}
	defer bus.Close()
	a := &agent{ctx: ctx, desktop: branding.DesktopPath()}
	if err := a.publish(bus); err != nil {
		return err
	}
	updates := make(chan snapshot, 8)
	go watchDaemon(ctx, updates)
	batteries := make(chan batteryUpdate, 8)
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		watchBatteries(ctx, batteries)
	}()
	defer func() {
		cancel()
		<-stopped
	}()
	var audio chan struct{}
	var stopAudio context.CancelFunc
	var previous, previousVisible snapshot
	huds := map[string]context.CancelFunc{}
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-bus.Context().Done():
			// The bus can stop while the parent's cancellation is still
			// propagating to this agent's child context.
			if err := parent.Err(); err != nil {
				return err
			}
			return errors.New("session bus disconnected")
		case shown := <-updates:
			next := pairedOnly(shown)
			a.visible.Store(&shown)
			a.state.Store(&next)
			if batteryChanged(previous, next) {
				select {
				case batteries <- batteryUpdate{next, time.Now().UnixMilli()}:
				case <-ctx.Done():
					return ctx.Err()
				}
			}
			if len(next) == 0 && stopAudio != nil {
				stopAudio()
				stopAudio = nil
				audio = nil
			}
			if len(next) > 0 && len(previous) == 0 {
				if _, err := exec.LookPath("pactl"); err == nil {
					audioCtx, stop := context.WithCancel(ctx)
					stopAudio = stop
					audio = make(chan struct{}, 1)
					go watchAudio(audioCtx, audio)
					go a.runProfiles(audioCtx, audio)
				} else {
					slog.Warn("pactl unavailable, automatic profiles disabled", "err", err)
				}
			}
			for addr, stop := range huds {
				if _, ok := shown[addr]; !ok {
					stop()
					delete(huds, addr)
				}
			}
			for addr := range shown {
				if _, existed := previousVisible[addr]; !existed && previousVisible != nil {
					hudCtx, stop := context.WithTimeout(ctx, time.Second)
					huds[addr] = stop
					go a.hud(hudCtx, bus, addr)
				}
			}
			previousVisible = shown
			changed := len(previous) != len(next)
			for addr, d := range next {
				prev, existed := previous[addr]
				changed = changed || !existed || !prev.AAPConnected && d.AAPConnected
			}
			if changed {
				signalAudio(audio)
			}
			previous = next
		}
	}
}

// Keep the state reader responsive even when the audio server is slow.
// One worker owns the selected rules for this continuous device session.
func (a *agent) runProfiles(ctx context.Context, audio <-chan struct{}) {
	selected := map[string]string{}
	var timer <-chan time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case <-audio:
			if timer == nil {
				timer = time.After(175 * time.Millisecond)
			}
		case <-timer:
			timer = nil
			latest := *a.state.Load()
			for addr := range selected {
				if _, ok := latest[addr]; !ok {
					delete(selected, addr)
				}
			}
			if err := automate(ctx, latest, selected); err != nil && ctx.Err() == nil {
				slog.Warn("profile automation", "err", err)
			}
		}
	}
}

func automate(ctx context.Context, devices snapshot, selected map[string]string) error {
	prefs, err := readPreferences()
	if err != nil {
		return err
	}
	var streams []stream
	queried := false
	for addr, d := range devices {
		rules := prefs.Profiles[addr]
		if !queried {
			for _, rule := range rules {
				if rule.Auto {
					streams, err = activeStreams(ctx)
					if err != nil {
						return err
					}
					queried = true
					break
				}
			}
		}
		name := choose(rules, streams)
		if name == "" {
			delete(selected, addr)
			continue
		}
		// Apply once per matching usage, preserving subsequent manual edits.
		if selected[addr] == name {
			continue
		}
		rule := rules[name]
		if rule.Noise != "" && !d.AAPConnected {
			continue
		}
		selected[addr] = name
		if err := rule.apply(ctx, d); err != nil {
			slog.Warn("applying automatic profile", "profile", name, "err", err)
		}
	}
	return nil
}
