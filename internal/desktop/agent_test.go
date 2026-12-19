package desktop

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/AlexAli29/auricle/internal/ipc"
	"github.com/godbus/dbus/v5"
)

const address = "A1:B2:C3:D4:E5:F6"

func TestPairedConnectionsOnly(t *testing.T) {
	state := ipc.FullState{Devices: []ipc.DeviceState{
		{Address: "01:01:01:01:01:01", Paired: false, Connected: true},
		{Address: "02:02:02:02:02:02", Paired: true, Connected: false},
		{Address: "--sim", Paired: true, Connected: true},
		{Address: strings.ToLower(address), Paired: true, Connected: true},
	}}
	got := connected(state)
	if len(got) != 1 || got[address].Address != address {
		t.Fatalf("unexpected HUD candidates %v", got)
	}
}

func TestOffProfileRequiresPermissionEvenWhenModeReadsOff(t *testing.T) {
	d := ipc.DeviceState{AAPConnected: true, NoiseMode: "off"}
	d.Capabilities.NoiseControl = true
	p := profile{Noise: "off"}
	for _, permission := range []string{"", "unknown", "off", "on"} {
		d.Settings = map[string]string{"allow_off": permission}
		if err := p.apply(t.Context(), d); (err == nil) != (permission == "on") {
			t.Errorf("allow_off=%q, got %v", permission, err)
		}
	}
}

func TestPrioritiesAndExactMatches(t *testing.T) {
	rules := map[string]profile{
		"Calls": {Auto: true}, "Music": {Auto: true}, "Focus": {Auto: true, App: "player, studio"},
		"Gaming": {Auto: true}, "Cinema": {Auto: true}, "Workout": {Auto: false, App: "run"},
	}
	media := func(role, app string) stream {
		return stream{Properties: map[string]string{"media.role": role, "application.process.binary": app}}
	}
	player := media("music", "PLAYER")
	phone := media("phone", "voip")
	paused := phone
	paused.Corked = true
	for _, tt := range []struct {
		want    string
		streams []stream
	}{
		{"", []stream{paused, media("", "run")}},
		{"Music", []stream{media("music", "player2")}},
		{"Focus", []stream{player, paused}},
		{"Gaming", []stream{media("video", "video"), media("Game", "game")}},
		{"Calls", []stream{player, phone}},
		{"Calls", []stream{phone, player}},
		{"Cinema", []stream{media("video", "movie")}},
	} {
		if got := choose(rules, tt.streams); got != tt.want {
			t.Errorf("choose(%v) = %q, want %q", tt.streams, got, tt.want)
		}
	}
}

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0700); err != nil {
		t.Fatal(err)
	}
}

func TestHUDInhibition(t *testing.T) {
	t.Setenv("HYPRLAND_INSTANCE_SIGNATURE", "test")
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	write(t, filepath.Join(dir, "hyprctl"), "#!/bin/sh\necho '{\"fullscreen\":2}'\n")
	if !quiet(t.Context(), nil) {
		t.Fatal("fullscreen window must inhibit HUD")
	}
	write(t, filepath.Join(dir, "hyprctl"), "#!/bin/sh\necho '{\"fullscreen\":1}'\n")
	write(t, filepath.Join(dir, "omarchy-shell"), "#!/bin/sh\necho on\n")
	if !quiet(t.Context(), nil) {
		t.Fatal("Omarchy DND must inhibit HUD")
	}
	t.Setenv("HYPRLAND_INSTANCE_SIGNATURE", "")
	t.Setenv("XDG_CURRENT_DESKTOP", "GNOME")
	write(t, filepath.Join(dir, "gsettings"), "#!/bin/sh\necho false\n")
	if !quiet(t.Context(), nil) {
		t.Fatal("GNOME DND must inhibit HUD")
	}
}

func eventually(t *testing.T, check func() bool) {
	t.Helper()
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		if check() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("condition timed out")
}

// Exercise a private message bus, real IPC server and isolated command stubs.
// The host's session bus, playback and Bluetooth are never touched.
func TestDesktopSession(t *testing.T) {
	exe, err := exec.LookPath("dbus-daemon")
	if err != nil {
		t.Skip("dbus-daemon is unavailable")
	}
	dir := t.TempDir()
	t.Setenv("XDG_RUNTIME_DIR", dir)
	t.Setenv("XDG_DATA_HOME", dir)
	t.Setenv("XDG_CURRENT_DESKTOP", "test")
	t.Setenv("HYPRLAND_INSTANCE_SIGNATURE", "")
	t.Setenv("PATH", dir)
	write(t, filepath.Join(dir, "auricle-desktop"), "#!/bin/sh\necho \"$*\" >> \"$XDG_RUNTIME_DIR/launch\"\n")
	pipe := filepath.Join(dir, "events")
	if err := syscall.Mkfifo(pipe, 0600); err != nil {
		t.Fatal(err)
	}
	events, err := os.OpenFile(pipe, os.O_RDWR, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer events.Close()
	write(t, filepath.Join(dir, "pactl"), `#!/bin/sh
case "$1 $4" in
  "subscribe ") exec /bin/cat "$XDG_RUNTIME_DIR/events" ;;
  "-f sink-inputs") echo '[{"properties":{"application.process.binary":"player"}}]' ;;
  "-f source-outputs") echo queried >> "$XDG_RUNTIME_DIR/queries"; echo '[]' ;;
  *) exit 1 ;;
esac
`)
	write(t, filepath.Join(dir, "auricle/desktop/preferences.json"), `{"hud":true,"battery_history":true,"profiles":{"`+address+`":{
      "Music":{"auto":true,"app":"player","noise":"anc"},
      "Calls":{"profile":"hfp"}
    }}}`)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	daemon := exec.CommandContext(ctx, exe, "--session", "--nofork", "--print-address=1")
	stdout, err := daemon.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := daemon.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { cancel(); _ = daemon.Wait() }()
	busAddr, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", strings.TrimSpace(busAddr))
	client, err := dbus.ConnectSessionBus()
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	var snapshot atomic.Pointer[ipc.FullState]
	snapshot.Store(&ipc.FullState{})
	server := ipc.NewServer(slog.Default(), func() any { return snapshot.Load() })
	writes := make(chan string, 10)
	for _, method := range []string{"set_noise_mode", "set_audio_profile"} {
		server.Handle(method, func(_ context.Context, raw json.RawMessage) (any, *ipc.Error) {
			var params map[string]string
			if err := json.Unmarshal(raw, &params); err != nil || params["address"] != address {
				return nil, &ipc.Error{Code: "bad_request", Message: "address"}
			}
			writes <- method + ":" + params["mode"] + params["profile"]
			return nil, nil
		})
	}
	serverDone := make(chan error, 1)
	go func() { serverDone <- server.Run(ctx) }()
	defer func() { cancel(); <-serverDone }()
	eventually(t, func() bool { _, err := os.Stat(ipc.SocketPath()); return err == nil })
	done := make(chan error, 1)
	go func() { done <- Run(ctx) }()
	defer func() {
		cancel()
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Error(err)
		}
	}()
	api := client.Object(busName, objectPath)
	devices := func() string {
		var raw string
		_ = api.CallWithContext(ctx, busName+".GetDevices", 0).Store(&raw)
		return raw
	}
	eventually(t, func() bool { return devices() == "{}" })
	// An active but unpaired transport may launch the HUD only. The paired
	// snapshot must promote it in place without launching another window.
	intro := &ipc.FullState{Introductions: []ipc.Introduction{{Address: address, ModelID: "pro-3", Name: "AirPods Pro 3"}}}
	snapshot.Store(intro)
	eventually(t, func() bool {
		server.Broadcast("state", intro)
		data, _ := os.ReadFile(filepath.Join(dir, "launch"))
		return string(data) == "--hud --device "+address+"\n"
	})
	if devices() != "{}" {
		t.Fatal("unpaired transport exposed to D-Bus controls")
	}
	d := ipc.DeviceState{Address: address, Paired: true, Connected: true, AAPConnected: true,
		Capabilities: ipc.Capabilities{NoiseControl: true}}
	d.Battery.Left = ipc.ComponentBattery{Present: true, Level: 71}
	report := func() {
		state := &ipc.FullState{Devices: []ipc.DeviceState{d}}
		snapshot.Store(state)
		server.Broadcast("state", state)
	}
	report()
	report()
	eventually(t, func() bool { return strings.Contains(devices(), address) })
	want := func(command string) {
		t.Helper()
		select {
		case received := <-writes:
			if received != command {
				t.Errorf("got %s want %s", received, command)
			}
		case <-time.After(3 * time.Second):
			t.Fatalf("missing %s", command)
		}
	}
	want("set_noise_mode:anc")
	eventually(t, func() bool {
		raw, err := os.ReadFile(filepath.Join(dir, "auricle/desktop/battery.json"))
		var h batteryHistory
		return err == nil && json.Unmarshal(raw, &h) == nil && h[address] != nil && len(h[address].Left) == 1 && h[address].Left[0].level == 71
	})
	if err := api.CallWithContext(ctx, busName+".SetNoiseMode", 0, address, "transparency").Err; err != nil {
		t.Fatal(err)
	}
	want("set_noise_mode:transparency")
	d.NoiseMode = "transparency"
	report()
	if _, err := events.WriteString("Event 'change' on sink-input #4\n"); err != nil {
		t.Fatal(err)
	}
	eventually(t, func() bool {
		data, _ := os.ReadFile(filepath.Join(dir, "queries"))
		return strings.Count(string(data), "queried") >= 2
	})
	if err := api.CallWithContext(ctx, busName+".ApplyProfile", 0, address, "Calls").Err; err != nil {
		t.Fatal(err)
	}
	want("set_audio_profile:hfp")
	if err := api.CallWithContext(ctx, busName+".SetNoiseMode", 0, address, "adaptive").Err; err == nil {
		t.Fatal("unsupported adaptive mode accepted")
	}
	if err := api.CallWithContext(ctx, busName+".QuickControls", 0).Err; err != nil {
		t.Fatal(err)
	}
	eventually(t, func() bool {
		data, _ := os.ReadFile(filepath.Join(dir, "launch"))
		return string(data) == "--hud --device "+address+"\n--quick\n"
	})
	d.Paired = false
	report()
	eventually(t, func() bool { return devices() == "{}" })
	if err := api.CallWithContext(ctx, busName+".SetNoiseMode", 0, address, "off").Err; err == nil {
		t.Fatal("unpaired write accepted")
	}
	if len(writes) != 0 {
		t.Fatal("unexpected extra writes")
	}
}

func TestDaemonRecovery(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	if err := os.MkdirAll(filepath.Dir(ipc.SocketPath()), 0700); err != nil {
		t.Fatal(err)
	}
	server, err := net.ListenUnix("unix", &net.UnixAddr{Name: ipc.SocketPath(), Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	if err := server.SetDeadline(time.Now().Add(6 * time.Second)); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	updates := make(chan snapshot)
	go watchDaemon(ctx, updates)
	for i := 0; i < 2; i++ {
		c, err := server.Accept()
		if err != nil {
			t.Fatal(err)
		}
		state := ipc.FullState{Devices: []ipc.DeviceState{{Address: address, Paired: true, Connected: true}}}
		if err := json.NewEncoder(c).Encode(ipc.Event{Event: "state", Data: state}); err != nil {
			t.Fatal(err)
		}
		c.Close()
		select {
		case got := <-updates:
			if _, ok := got[address]; !ok {
				t.Fatal("missing connected device")
			}
		case <-time.After(time.Second):
			t.Fatal("snapshot not received")
		}
		select {
		case got := <-updates:
			if got != nil {
				t.Fatal("stale state published on EOF")
			}
		case <-time.After(time.Second):
			t.Fatal("stale state retained after EOF")
		}
	}
}

func TestIntroductionHasNoControlSurface(t *testing.T) {
	fs := ipc.FullState{Introductions: []ipc.Introduction{{Address: address, ModelID: "pro-3"}, {Address: "--sim", ModelID: "pro-3"}}}
	shown := visible(fs)
	if len(shown) != 1 || !shown[address].Connecting || len(pairedOnly(shown)) != 0 {
		t.Fatalf("unexpected snapshot %+v", shown)
	}
	fs.Devices = []ipc.DeviceState{{Address: address, Paired: true, Connected: true}}
	shown = visible(fs)
	if len(shown) != 1 || !pairedOnly(shown)[address].Connected {
		t.Fatalf("missing paired state %+v", shown)
	}
}
