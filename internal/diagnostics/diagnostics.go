// Package diagnostics runs environment health checks so failures are
// explainable in one place instead of scattered log lines.
package diagnostics

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"

	"github.com/godbus/dbus/v5"
	"golang.org/x/sys/unix"

	"github.com/AlexAli29/auricle/internal/ipc"
)

// Run executes all environment checks. extra lets the caller append
// state-dependent checks (e.g. per-device AAP link status).
func Run(ctx context.Context, extra []ipc.Check) []ipc.Check {
	checks := []ipc.Check{
		checkRuntimeDir(),
		checkBlueZ(ctx),
		checkL2CAP(),
		checkAudioServer(ctx),
		checkWirePlumber(ctx),
		checkNotifications(),
		checkTrayHost(),
	}
	return append(checks, extra...)
}

func ok(id, title, detail string) ipc.Check {
	return ipc.Check{ID: id, Title: title, Status: "ok", Detail: detail}
}

func warn(id, title, detail string) ipc.Check {
	return ipc.Check{ID: id, Title: title, Status: "warn", Detail: detail}
}

func fail(id, title, detail string) ipc.Check {
	return ipc.Check{ID: id, Title: title, Status: "fail", Detail: detail}
}

func checkRuntimeDir() ipc.Check {
	const title = "Session runtime directory"
	dir := os.Getenv("XDG_RUNTIME_DIR")
	if dir == "" {
		return warn("runtime_dir", title,
			"XDG_RUNTIME_DIR is unset; using /run/user fallback for the control socket.")
	}
	return ok("runtime_dir", title, dir)
}

func checkBlueZ(ctx context.Context) ipc.Check {
	const title = "Bluetooth service (BlueZ)"
	conn, err := dbus.ConnectSystemBus()
	if err != nil {
		return fail("bluez", title, "Cannot reach the system D-Bus: "+err.Error())
	}
	defer conn.Close()

	var objects map[dbus.ObjectPath]map[string]map[string]dbus.Variant
	call := conn.Object("org.bluez", "/").CallWithContext(ctx,
		"org.freedesktop.DBus.ObjectManager.GetManagedObjects", 0)
	if call.Err != nil {
		return fail("bluez", title,
			"bluetoothd is not reachable on the system bus: "+call.Err.Error())
	}
	if err := call.Store(&objects); err != nil {
		return fail("bluez", title, "Unexpected BlueZ reply: "+err.Error())
	}
	adapters, powered := 0, 0
	for _, ifaces := range objects {
		if props, isAdapter := ifaces["org.bluez.Adapter1"]; isAdapter {
			adapters++
			if v, has := props["Powered"]; has {
				if p, _ := v.Value().(bool); p {
					powered++
				}
			}
		}
	}
	switch {
	case adapters == 0:
		return fail("bluez", title, "BlueZ is running but no Bluetooth adapter was found.")
	case powered == 0:
		return warn("bluez", title, "Bluetooth adapter is present but powered off.")
	default:
		return ok("bluez", title, fmt.Sprintf("%d adapter(s), %d powered.", adapters, powered))
	}
}

func checkL2CAP() ipc.Check {
	const title = "Bluetooth control channel (L2CAP)"
	fd, err := unix.Socket(unix.AF_BLUETOOTH, unix.SOCK_SEQPACKET|unix.SOCK_CLOEXEC, unix.BTPROTO_L2CAP)
	if err != nil {
		return fail("l2cap", title,
			"Cannot create an L2CAP socket ("+err.Error()+"); earbud battery/controls need this kernel feature.")
	}
	unix.Close(fd)
	return ok("l2cap", title, "L2CAP sockets are available to this user.")
}

func checkAudioServer(ctx context.Context) ipc.Check {
	const title = "Audio server (PipeWire)"
	// Primary target: PipeWire with WirePlumber tooling.
	if out, err := exec.CommandContext(ctx, "wpctl", "status").Output(); err == nil {
		first, _, _ := strings.Cut(string(out), "\n")
		if strings.Contains(first, "PipeWire") {
			return ok("audio", title, strings.TrimSpace(first))
		}
	}
	// PulseAudio (or the pulse shim) via pactl.
	if out, err := exec.CommandContext(ctx, "pactl", "info").Output(); err == nil {
		for line := range strings.SplitSeq(string(out), "\n") {
			if rest, found := strings.CutPrefix(line, "Server Name:"); found {
				name := strings.TrimSpace(rest)
				if strings.Contains(name, "PipeWire") {
					return ok("audio", title, name)
				}
				return warn("audio", title, name+" (PipeWire recommended; profile switching may differ).")
			}
		}
	}
	return warn("audio", title,
		"Neither wpctl nor pactl responded; audio profile display and switching are disabled.")
}

func checkWirePlumber(ctx context.Context) ipc.Check {
	const title = "Session manager (WirePlumber)"
	out, err := exec.CommandContext(ctx, "systemctl", "--user", "is-active", "wireplumber").Output()
	state := strings.TrimSpace(string(out))
	if err != nil || state != "active" {
		if state == "" {
			state = "unknown"
		}
		return warn("wireplumber", title,
			"wireplumber user service is "+state+"; Bluetooth audio routing may not work.")
	}
	return ok("wireplumber", title, "active")
}

func checkNotifications() ipc.Check {
	const title = "Desktop notifications"
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		return warn("notifications", title, "Cannot reach the session bus: "+err.Error())
	}
	defer conn.Close()
	var owned bool
	err = conn.BusObject().Call("org.freedesktop.DBus.NameHasOwner", 0,
		"org.freedesktop.Notifications").Store(&owned)
	if err != nil || !owned {
		return warn("notifications", title, "No notification server is running.")
	}
	return ok("notifications", title, "Notification server present.")
}

func checkTrayHost() ipc.Check {
	const title = "System tray support"
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		return warn("tray", title, "Cannot reach the session bus: "+err.Error())
	}
	defer conn.Close()
	var owned bool
	err = conn.BusObject().Call("org.freedesktop.DBus.NameHasOwner", 0,
		"org.kde.StatusNotifierWatcher").Store(&owned)
	if err != nil || !owned {
		return warn("tray", title,
			"No StatusNotifier host found. On GNOME, enable the AppIndicator extension "+
				"(preinstalled on Ubuntu) to see the tray icon.")
	}
	return ok("tray", title, "StatusNotifier host present.")
}
