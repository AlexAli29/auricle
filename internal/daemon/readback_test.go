package daemon

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/AlexAli29/auricle/internal/airpods/aap"
	"github.com/AlexAli29/auricle/internal/ipc"
	"github.com/AlexAli29/auricle/internal/spatial"
)

func TestPro3StableOffIsEventuallyPublished(t *testing.T) {
	client := new(aap.Client)
	rt := &deviceRuntime{aapClient: client, noiseMode: aap.NoiseModeANC}
	rt.model.ID = "pro-3"
	d := &Daemon{
		server:    ipc.NewServer(slog.Default(), nil),
		batteries: &batteryStore{entries: make(map[string]persistedBattery)},
		spatial:   spatial.NewController(slog.Default()),
		devices:   map[string]*deviceRuntime{"AA": rt},
		effects:   make(chan func(context.Context), 1),
	}
	t.Cleanup(func() { _ = d.spatial.Close() })
	d.mu.Lock()
	d.observeMode("AA", rt, client, aap.NoiseModeOff)
	d.mu.Unlock()
	// The tray refresh is enqueued after the new state has been broadcast.
	select {
	case <-d.effects:
		if d.fullState().Devices[0].NoiseMode != "off" {
			t.Fatal("a stable Off report was lost")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no update for a stable Off report")
	}
}

func TestPro3InitialOffIsProvisional(t *testing.T) {
	c := new(aap.Client)
	rt := &deviceRuntime{aapClient: c}
	rt.model.ID = "pro-3"
	d := &Daemon{devices: map[string]*deviceRuntime{"AA": rt}}
	d.mu.Lock()
	defer d.mu.Unlock()
	defer rt.stopChecks()
	if !d.observeMode("AA", rt, c, aap.NoiseModeOff) || d.observeMode("AA", rt, c, aap.NoiseModeOff) {
		t.Fatal("expected exactly one recheck")
	}
	if rt.noiseMode != aap.NoiseModeUnknown {
		t.Fatal("published provisional Off")
	}
	if d.observeMode("AA", rt, c, aap.NoiseModeAdaptive) || rt.noiseMode != aap.NoiseModeAdaptive || rt.modeCheck != nil {
		t.Fatal("corrected report must cancel provisional Off")
	}
	d.observeMode("AA", rt, c, aap.NoiseModeOff)
	d.resetLiveState(rt)
	if rt.modeCheck != nil || rt.noiseMode != aap.NoiseModeUnknown {
		t.Fatal("check survived disconnect")
	}
	rt.inEarCount = 1
	rt.noiseMode = aap.NoiseModeTransparency
	d.observeMode("AA", rt, c, aap.NoiseModeAdaptive)
	d.observeMode("AA", rt, c, aap.NoiseModeTransparency)
	if rt.modeCheck != nil || rt.noiseMode != aap.NoiseModeTransparency {
		t.Fatal("transient handoff escaped")
	}
	rt.model.ID = "pro"
	if d.observeMode("AA", rt, c, aap.NoiseModeOff) || rt.noiseMode != aap.NoiseModeOff {
		t.Fatal("unexpected delay on another model")
	}
}

func TestRecheckOnlyForSilentWriteOnSameIdleSession(t *testing.T) {
	controller := spatial.NewController(slog.Default())
	t.Cleanup(func() { _ = controller.Close() })
	for _, which := range []string{"silent", "ack", "workout", "replaced", "cancelled"} {
		t.Run(which, func(t *testing.T) {
			t.Parallel()
			client := new(aap.Client)
			called := make(chan bool, 2)
			rt := &deviceRuntime{aapClient: client, settings: map[string]string{"volume_swipe": "on"}, renewControl: func() { called <- true }}
			d := &Daemon{devices: map[string]*deviceRuntime{"AA": rt}, spatial: controller}
			if rt.settingMatches("missing", false) || rt.settingMatches("missing", 0) {
				t.Fatal("missing setting matched")
			}
			d.checkSetting("AA", client, "volume_swipe", false)
			d.mu.Lock()
			switch which {
			case "ack":
				rt.settings["volume_swipe"] = "off"
			case "workout":
				rt.workout = &workout{}
			case "replaced":
				rt.aapClient = new(aap.Client)
			case "cancelled":
				rt.stopChecks()
			}
			d.mu.Unlock()
			select {
			case <-called:
				if which != "silent" {
					t.Fatal("unexpected refresh")
				}
			case <-time.After(1100 * time.Millisecond):
				if which == "silent" {
					t.Fatal("missed silent write")
				}
			}
		})
	}
}
