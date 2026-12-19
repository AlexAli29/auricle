package daemon

import (
	"context"
	"testing"
	"time"

	"github.com/AlexAli29/auricle/internal/airpods/aap"
	"github.com/AlexAli29/auricle/internal/bluetooth"
	"github.com/AlexAli29/auricle/internal/ipc"
)

func TestDisconnectRevokesStateAndIgnoresQueuedEvents(t *testing.T) {
	client := new(aap.Client)
	rt := &deviceRuntime{bt: bluetooth.Device{Address: "AA", Paired: true, Connected: true}, aapClient: client, aapConnected: true,
		battery: ipc.BatteryState{Left: ipc.ComponentBattery{Level: 95, Present: true, Charging: true}}, primarySide: "right", settings: map[string]string{"ear_detection": "on"}, inEarCount: 1}
	d := &Daemon{effects: make(chan func(context.Context), 4), devices: map[string]*deviceRuntime{"AA": rt}}
	d.resetLiveState(rt)
	if rt.aapClient != nil || rt.aapConnected || rt.settings != nil || rt.inEarCount != -1 || rt.primarySide != "" || rt.battery.Left.Level != 95 || rt.battery.Left.Present || rt.battery.Left.Charging {
		t.Errorf("stale state %+v", rt)
	}
	rt.aapClient = new(aap.Client)
	d.handleAAPEvent("AA", client, aap.Event{Ear: &aap.EarEvent{}})
	if rt.inEarCount != -1 || rt.aapConnected {
		t.Error("late frame changed new connection")
	}
	d.handleDeviceUpdate(t.Context(), bluetooth.Device{Address: "AA", Paired: false})
	if len(d.devices) > 0 {
		t.Fatal("unpaired device remains")
	}
}

func TestAutoConnectIsBoundedAndRespectsManualDisconnect(t *testing.T) {
	now := time.Now()
	rt := &deviceRuntime{bt: bluetooth.Device{Address: "AA", Paired: true}}
	d := &Daemon{effects: make(chan func(context.Context), 4), devices: map[string]*deviceRuntime{"AA": rt}, manualDisconnect: map[string]bool{"AA": true}}
	expect := func(want bool) {
		t.Helper()
		_, got := d.reserveAutoConnect(now)
		if (got != nil) != want {
			t.Fatalf("auto-connect at %v got %v, want %v", now, got, want)
		}
	}
	expect(false)
	delete(d.manualDisconnect, "AA")
	d.devices["BB"] = &deviceRuntime{}
	expect(false)
	delete(d.devices, "BB")
	for range 3 {
		expect(true)
		expect(false)
		rt.connecting = false
		expect(false)
		now = now.Add(time.Minute)
	}
	expect(false)
	d.reconcileDevices(t.Context(), nil)
	if len(d.devices) != 0 {
		t.Error("stale device after lost removal")
	}
}

func TestModeGatesApplyToIndividualAndCycleWrites(t *testing.T) {
	rt := deviceRuntime{settings: map[string]string{"allow_off": "off"}}
	if rt.supportsModes(2) {
		t.Fatal("ANC on unsupported hardware")
	}
	rt.model.Caps.NoiseControl = true
	for _, mask := range []int{1, 8, 2 | 1, 2 | 8, 15} {
		if rt.supportsModes(mask) {
			t.Fatalf("accepted unsupported mask %d", mask)
		}
	}
	if !rt.supportsModes(2 | 4) {
		t.Fatal("rejected ANC and transparency")
	}
	rt.model.Caps.AdaptiveMode = true
	for _, value := range []string{"", "unknown", "off"} {
		rt.settings["allow_off"] = value
		if rt.supportsModes(1) || rt.supportsModes(15) || !rt.supportsModes(14) {
			t.Fatalf("unexpected modes with allow_off=%q", value)
		}
	}
	rt.settings["allow_off"] = "on"
	if !rt.supportsModes(1) || !rt.supportsModes(15) {
		t.Fatal("rejected supported cycle")
	}
	d := &Daemon{}
	d.resetLiveState(&rt)
	if rt.supportsModes(1) {
		t.Fatal("Off permission survived a disconnect")
	}
}

func TestIntroductionNeedsAnActiveUnpairedProduct(t *testing.T) {
	known := bluetooth.Device{Address: "aa", Connected: true, Modalias: "bluetooth:v004Cp2027d0001"}
	paired, idle := known, known
	paired.Paired = true
	idle.Connected = false
	got := introductions([]bluetooth.Device{paired, idle, {Address: "cc", Connected: true, Alias: "AirPods Pro 3"}, known})
	if len(got) != 1 || got[0].Address != "AA" || got[0].ModelID != "pro-3" {
		t.Fatalf("unexpected introductions %+v", got)
	}
}
