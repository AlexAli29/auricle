package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/AlexAli29/auricle/internal/ipc"
	"github.com/godbus/dbus/v5"
	"github.com/godbus/dbus/v5/introspect"
)

const (
	busName                    = "dev.auricle.Agent"
	objectPath dbus.ObjectPath = "/dev/auricle/Agent"
)

func (a *agent) publish(bus *dbus.Conn) error {
	node := &introspect.Node{Interfaces: []introspect.Interface{{Name: busName, Methods: introspect.Methods(a)}}}
	if err := bus.Export(a, objectPath, busName); err != nil {
		return err
	}
	if err := bus.Export(introspect.NewIntrospectable(node), objectPath, "org.freedesktop.DBus.Introspectable"); err != nil {
		return err
	}
	reply, err := bus.RequestName(busName, dbus.NameFlagDoNotQueue)
	if err != nil {
		return err
	}
	if reply != dbus.RequestNameReplyPrimaryOwner {
		return errors.New("desktop agent already running")
	}
	return nil
}

func desktopPath() string {
	if self, err := os.Executable(); err == nil {
		path := filepath.Join(filepath.Dir(self), "auricle-desktop")
		if _, err := exec.LookPath(path); err == nil {
			return path
		}
	}
	return "auricle-desktop"
}

func (a *agent) launch(args ...string) *dbus.Error {
	cmd := exec.CommandContext(a.ctx, a.desktop, args...)
	if err := cmd.Start(); err != nil {
		return dbus.MakeFailedError(err)
	}
	go func() {
		if err := cmd.Wait(); err != nil && a.ctx.Err() == nil {
			slog.Warn("desktop client exited", "err", err)
		}
	}()
	return nil
}

func (a *agent) Open() *dbus.Error          { return a.launch() }
func (a *agent) QuickControls() *dbus.Error { return a.launch("--quick") }

func (a *agent) GetDevices() (string, *dbus.Error) {
	snapshot := a.state.Load()
	if snapshot == nil || *snapshot == nil {
		return "", dbus.MakeFailedError(errors.New("daemon unavailable"))
	}
	data, err := json.Marshal(*snapshot)
	if err != nil {
		return "", dbus.MakeFailedError(err)
	}
	return string(data), nil
}

func (a *agent) device(address string) (ipc.DeviceState, bool) {
	if snapshot := a.state.Load(); snapshot != nil {
		d, ok := (*snapshot)[strings.ToUpper(address)]
		return d, ok
	}
	return ipc.DeviceState{}, false
}

func (a *agent) SetNoiseMode(address, mode string) *dbus.Error {
	if mode == "" {
		return dbus.MakeFailedError(errors.New("missing mode"))
	}
	return a.apply(address, profile{Noise: mode})
}

func (a *agent) ApplyProfile(address, name string) *dbus.Error {
	prefs, err := readPreferences()
	if err != nil {
		return dbus.MakeFailedError(err)
	}
	p, ok := prefs.Profiles[strings.ToUpper(address)][name]
	if !ok || p.Noise == "" && p.Profile == "" {
		return dbus.MakeFailedError(errors.New("missing or unconfigured profile"))
	}
	return a.apply(address, p)
}

func (a *agent) apply(address string, p profile) *dbus.Error {
	d, ok := a.device(address)
	if !ok {
		return dbus.MakeFailedError(errors.New("device is offline"))
	}
	if err := p.apply(a.ctx, d); err != nil {
		return dbus.MakeFailedError(err)
	}
	return nil
}

func (a *agent) hud(ctx context.Context, bus *dbus.Conn, addr string) {
	p, err := readPreferences()
	if err != nil {
		slog.Warn("reading HUD preferences", "err", err)
		return
	}
	if !p.HUD {
		return
	}
	if quiet(ctx, bus) || ctx.Err() != nil {
		return
	}
	if _, ok := a.device(addr); !ok {
		return
	}
	if err := a.launch("--hud", "--device", addr); err != nil {
		slog.Warn("launching HUD", "err", err)
	}
}

// Wayland has no universal fullscreen or DND query. Use read-only hints
// from the current session. No compositor rules or settings are changed.
func quiet(ctx context.Context, bus *dbus.Conn) bool {
	probe := func(name string, args ...string) string {
		out, err := exec.CommandContext(ctx, name, args...).Output()
		if err != nil {
			return ""
		}
		return strings.TrimSpace(string(out))
	}
	if os.Getenv("HYPRLAND_INSTANCE_SIGNATURE") != "" {
		var window struct {
			Fullscreen int `json:"fullscreen"`
		}
		raw := probe("hyprctl", "-j", "activewindow")
		if json.Unmarshal([]byte(raw), &window) != nil || window.Fullscreen&2 != 0 {
			return true
		}
		if probe("omarchy-shell", "notifications", "isDnd") == "on" {
			return true
		}
	}
	if strings.Contains(strings.ToUpper(os.Getenv("XDG_CURRENT_DESKTOP")), "GNOME") &&
		probe("gsettings", "get", "org.gnome.desktop.notifications", "show-banners") != "true" {
		return true
	}
	const notifications = "org.freedesktop.Notifications"
	obj := bus.Object(notifications, "/org/freedesktop/Notifications")
	for _, key := range [][2]string{{notifications, "Inhibited"}, {"org.dunstproject.cmd0", "paused"}} {
		var setting dbus.Variant
		call := obj.CallWithContext(ctx, "org.freedesktop.DBus.Properties.Get", dbus.FlagNoAutoStart, key[0], key[1])
		if call.Store(&setting) == nil && setting.Value() == true {
			return true
		}
	}
	return false
}
