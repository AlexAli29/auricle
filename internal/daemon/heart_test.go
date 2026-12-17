package daemon

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/AlexAli29/auricle/internal/airpods"
	"github.com/AlexAli29/auricle/internal/airpods/aap"
	"github.com/AlexAli29/auricle/internal/bluetooth"
	"github.com/AlexAli29/auricle/internal/ipc"
	"github.com/AlexAli29/auricle/internal/spatial"
)

func TestWorkoutRejectsInvalidState(t *testing.T) {
	rt := &deviceRuntime{aapConnected: true, aapClient: new(aap.Client), bt: bluetooth.Device{Connected: true}}
	d := &Daemon{devices: map[string]*deviceRuntime{"AA": rt}}
	for _, params := range []string{"{}", `{"address":"AA"}`, `{"address":"AA","enabled":null}`} {
		if _, err := d.setHeartRate(t.Context(), []byte(params)); err == nil || err.Code != ipc.CodeBadRequest {
			t.Fatalf("accepted %s", params)
		}
	}
	check := func(want string) {
		t.Helper()
		if err := d.startWorkout("AA", t.Context()); err == nil || err.Code != want {
			t.Fatalf("expected %s, got %+v", want, err)
		}
	}
	check(ipc.CodeDeviceNotFound)
	rt.bt.Paired = true
	rt.model, _ = airpods.Identify("", "AirPods Pro 3")
	check(ipc.CodeNotSupported)
	rt.model, _ = airpods.Identify("bluetooth:v004Cp2027dD415", "")
	check(ipc.CodeNotSupported)
	rt.heartService = 19
	check(ipc.CodeBadRequest)
	rt.ear.Primary = "in_ear"
	rt.heartDisabled = true
	check(ipc.CodeNotSupported)
}

func TestWorkoutGates(t *testing.T) {
	start := time.Now()
	w := &workout{owner: t.Context(), service: 20, started: start}
	rt := &deviceRuntime{ear: ipc.EarState{Secondary: "in_ear"}, workout: w}
	sample := aap.HeartSample{Service: 20, BPM: 78, Confidence: 127, ReceivedAt: start}
	check := func(ok bool) {
		t.Helper()
		owner, msg := rt.heartReport("AA", &sample)
		if (owner != nil) != ok || (ok && (msg.BPM != 78 || msg.Address != "AA" || msg.Timestamp != sample.ReceivedAt.UnixMilli())) {
			t.Fatalf("%+v, want valid=%v", msg, ok)
		}
	}
	check(false)
	sample.Confidence = 201
	check(true)
	check(false)
	sample.ReceivedAt = start.Add(time.Second)
	check(false)
	sample.Counter++
	check(true)
	sample.ReceivedAt = start.Add(2 * time.Second)
	sample.Counter++
	rt.ear.Secondary = "in_case"
	check(false)
	rt.ear.Primary = "in_ear"
	sample.Service = 19
	check(false)
	w.service = 19
	check(true)
	rt.workout = nil
	check(false)
}

// A local SEQPACKET peer stands in for L2CAP. The two IPC clients exercise
// the actual Linux Unix-socket path and concurrent event delivery.
func TestPrivateWorkoutPipeline(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	fds, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_NONBLOCK|unix.SOCK_SEQPACKET, 0)
	if err != nil {
		t.Fatal(err)
	}
	peer := os.NewFile(uintptr(fds[0]), "accessory")
	defer peer.Close()
	if err := peer.SetDeadline(time.Now().Add(4 * time.Second)); err != nil {
		t.Fatal(err)
	}
	log := slog.Default()
	client := aap.NewClient(os.NewFile(uintptr(fds[1]), "host"), log)
	model, _ := airpods.Identify("bluetooth:v004Cp2027dD415", "")
	rt := &deviceRuntime{model: model, bt: bluetooth.Device{Address: "AA", Connected: true, Paired: true}, aapClient: client, ear: ipc.EarState{Primary: "in_ear"}}
	d := &Daemon{rootCtx: ctx, log: log, spatial: spatial.NewController(log), devices: map[string]*deviceRuntime{"AA": rt}, effects: make(chan func(context.Context), 16), batteries: &batteryStore{entries: make(map[string]persistedBattery)}}
	d.server = ipc.NewServer(log, func() any { return d.fullState() })
	d.registerHandlers()
	done := make(chan error, 2)
	go func() { done <- client.Run(ctx) }()
	go func() { done <- d.server.Run(ctx) }()
	path := ipc.SocketPath()
	deadline := time.Now().Add(2 * time.Second)
	for {
		if info, err := os.Stat(path); err == nil && info.Mode().Perm() == 0600 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("private IPC socket unavailable")
		}
		time.Sleep(time.Millisecond)
	}
	inject := func(frame string) {
		t.Helper()
		wire, err := hex.DecodeString(frame)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = peer.Write(wire); err != nil {
			t.Fatal(err)
		}
		select {
		case ev := <-client.Events():
			d.handleAAPEvent("AA", client, ev)
		case <-time.After(time.Second):
			t.Fatal("no AAP event")
		}
	}
	assertWire := func(frame string) {
		t.Helper()
		p := make([]byte, 128)
		n, err := peer.Read(p)
		if err != nil || hex.EncodeToString(p[:n]) != frame {
			t.Fatalf("wire %x %v, want %s", p[:n], err, frame)
		}
	}
	// Descriptor for service 20, no actual sensor samples yet.
	inject("0400040017000000100007002a050814120101")
	dial := func() (net.Conn, *json.Decoder) {
		t.Helper()
		c, err := net.Dial("unix", path)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Close() })
		if err := c.SetDeadline(time.Now().Add(3 * time.Second)); err != nil {
			t.Fatal(err)
		}
		return c, json.NewDecoder(c)
	}
	owner, a := dial()
	other, b := dial()
	read := func(r *json.Decoder, expected string) map[string]any {
		t.Helper()
		var v map[string]any
		if err := r.Decode(&v); err != nil {
			t.Fatal(err)
		}
		if expected != "" && v["event"] != expected {
			t.Fatalf("want %s got %v", expected, v)
		}
		return v
	}
	read(a, "state")
	read(b, "state")
	command := func(c net.Conn, enable bool) {
		t.Helper()
		if _, err := fmt.Fprintf(c, "{\"id\":1,\"method\":\"set_heart_rate\",\"params\":{\"address\":\"AA\",\"enabled\":%t}}\n", enable); err != nil {
			t.Fatal(err)
		}
	}
	command(owner, true)
	read(a, "state")
	read(b, "state")
	if read(a, "")["result"] == nil {
		t.Fatal("failed to start")
	}
	assertWire("04000400170000001000100008e346420b085410021a050140420f00")
	// Synthetic, structurally valid payload. No real user data.
	inject("040004001700000010001c00080110033a1608141a12014ed2010000000000000000000000100000")
	msg := read(a, "heart_rate")["data"].(map[string]any)
	if msg["bpm"] != float64(78) || msg["quality"] != "good" || msg["address"] != "AA" {
		t.Fatalf("bad report %v", msg)
	}
	command(other, false)
	if reply := read(b, ""); reply["error"] == nil {
		t.Fatalf("measurement leaked or ownership bypassed: %v", reply)
	}
	owner.Close()
	read(b, "state")
	assertWire("04000400170000001000100008ed46420b085410021a050100000000")
	cancel()
	for range 2 {
		select {
		case err := <-done:
			if !errors.Is(err, context.Canceled) {
				t.Errorf("unexpected shutdown: %v", err)
			}
		case <-time.After(time.Second):
			t.Fatal("shutdown stalled")
		}
	}
}
