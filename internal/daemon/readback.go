package daemon

import (
	"context"
	"time"

	"github.com/AlexAli29/auricle/internal/airpods/aap"
)

// Only the owning session may complete a readback. A timer that has already
// fired still has to match both its client and its slot under d.mu.
func (rt *deviceRuntime) stopChecks() {
	rt.renewControl = nil
	if rt.settingCheck != nil {
		rt.settingCheck.Stop()
		rt.settingCheck = nil
	}
	if rt.modeCheck != nil {
		rt.modeCheck.Stop()
		rt.modeCheck = nil
	}
}

// Pro 3 may report Off just before Adaptive or alternate between modes
// during a primary-earbud handoff. Only wait for these unstable transitions.
// A normal mode change with both buds in the ears is delivered immediately.
func (d *Daemon) observeMode(key string, rt *deviceRuntime, client *aap.Client, mode aap.NoiseMode) bool {
	if rt.modeCheck != nil {
		if rt.modeCandidate == mode {
			return false
		}
		rt.modeCheck.Stop()
		rt.modeCheck = nil
	}
	if mode == rt.noiseMode {
		return false
	}
	var delay time.Duration
	if rt.model.ID == "pro-3" {
		switch {
		case mode == aap.NoiseModeOff:
			delay = 425 * time.Millisecond
		case rt.inEarCount == 1:
			delay = 100 * time.Millisecond
		}
	}
	if delay == 0 {
		rt.noiseMode = mode
		return false
	}
	rt.modeCandidate = mode
	var check *time.Timer
	check = time.AfterFunc(delay, func() {
		d.mu.Lock()
		if d.devices[key] != rt || rt.aapClient != client || rt.modeCheck != check {
			d.mu.Unlock()
			return
		}
		rt.modeCheck = nil
		rt.noiseMode = mode
		d.mu.Unlock()
		d.broadcastState()
		d.enqueue(func(_ context.Context) { d.refreshTray() })
	})
	rt.modeCheck = check
	return mode == aap.NoiseModeOff
}

// Some Pro 3 firmware only sends these settings in the initial snapshot.
// Give the normal echo a chance first. Never recycle a sensor session or
// resend the mutation: if the readback fails the UI must show a timeout.
func (d *Daemon) checkSetting(key string, client *aap.Client, name string, want any) {
	d.mu.Lock()
	rt := d.devices[key]
	if rt == nil || rt.aapClient != client {
		d.mu.Unlock()
		return
	}
	if rt.renewControl == nil {
		d.mu.Unlock()
		d.scheduleRefreshBurst(key)
		return
	}
	if rt.settingCheck != nil {
		rt.settingCheck.Stop()
	}
	var check *time.Timer
	check = time.AfterFunc(450*time.Millisecond, func() {
		d.workoutMu.Lock()
		defer d.workoutMu.Unlock()
		spatial := d.spatial.Status()
		d.mu.Lock()
		defer d.mu.Unlock()
		if d.devices[key] != rt || rt.settingCheck != check || rt.aapClient != client {
			return
		}
		rt.settingCheck = nil
		if rt.workout != nil || spatial.Active && spatial.Mode == "tracked" && spatial.Address == key {
			return
		}
		if !rt.settingMatches(name, want) && rt.renewControl != nil {
			rt.renewControl()
		}
	})
	rt.settingCheck = check
	d.mu.Unlock()
}

func (rt *deviceRuntime) settingMatches(key string, want any) bool {
	switch v := want.(type) {
	case bool:
		return v && rt.settings[key] == "on" || !v && rt.settings[key] == "off"
	case int:
		n, ok := rt.levels[key]
		return ok && v == n
	}
	return false
}
