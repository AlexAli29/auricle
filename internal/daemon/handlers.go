package daemon

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"time"

	"github.com/AlexAli29/auricle/internal/airpods/aap"
	"github.com/AlexAli29/auricle/internal/audio"
	"github.com/AlexAli29/auricle/internal/branding"
	"github.com/AlexAli29/auricle/internal/diagnostics"
	"github.com/AlexAli29/auricle/internal/ipc"
)

type addressParams struct {
	Address string `json:"address"`
}

type noiseModeParams struct {
	Address string `json:"address"`
	Mode    string `json:"mode"`
}

type profileParams struct {
	Address string `json:"address"`
	Profile string `json:"profile"`
}

type renameParams struct {
	Address string `json:"address"`
	Name    string `json:"name"`
}

func (d *Daemon) registerHandlers() {
	s := d.server

	s.Handle("ping", func(ctx context.Context, _ json.RawMessage) (any, *ipc.Error) {
		return map[string]string{"version": branding.Version}, nil
	})

	s.Handle("get_state", func(ctx context.Context, _ json.RawMessage) (any, *ipc.Error) {
		return d.fullState(), nil
	})

	s.Handle("get_settings", func(ctx context.Context, _ json.RawMessage) (any, *ipc.Error) {
		return d.store.Get(), nil
	})

	s.Handle("set_settings", func(ctx context.Context, params json.RawMessage) (any, *ipc.Error) {
		if len(params) == 0 {
			return nil, &ipc.Error{Code: ipc.CodeBadRequest, Message: "missing settings patch"}
		}
		updated, err := d.store.Update(params)
		if err != nil {
			return nil, &ipc.Error{Code: ipc.CodeBadRequest, Message: err.Error()}
		}
		return updated, nil
	})

	s.Handle("set_noise_mode", func(ctx context.Context, params json.RawMessage) (any, *ipc.Error) {
		var p noiseModeParams
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, &ipc.Error{Code: ipc.CodeBadRequest, Message: err.Error()}
		}
		mode, err := aap.NoiseModeFromString(p.Mode)
		if err != nil {
			return nil, &ipc.Error{Code: ipc.CodeBadRequest, Message: err.Error()}
		}
		client, ierr := d.aapClientFor(p.Address)
		if ierr != nil {
			return nil, ierr
		}
		if err := client.SetNoiseMode(mode); err != nil {
			return nil, &ipc.Error{Code: ipc.CodeInternal, Message: err.Error()}
		}
		return nil, nil
	})

	// set_conversation_awareness is kept as a convenience alias for the
	// generic setting call below.
	s.Handle("set_conversation_awareness", func(ctx context.Context, params json.RawMessage) (any, *ipc.Error) {
		var p struct {
			Address string `json:"address"`
			Enabled bool   `json:"enabled"`
		}
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, &ipc.Error{Code: ipc.CodeBadRequest, Message: err.Error()}
		}
		return d.setBoolSetting(p.Address, "conversation_awareness", p.Enabled)
	})

	// Head tracking streams ~25 Hz sensor samples as "head" events. It is
	// off by default because it costs accessory battery.
	s.Handle("set_head_tracking", func(ctx context.Context, params json.RawMessage) (any, *ipc.Error) {
		var p struct {
			Address string `json:"address"`
			Enabled bool   `json:"enabled"`
		}
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, &ipc.Error{Code: ipc.CodeBadRequest, Message: err.Error()}
		}
		client, ierr := d.aapClientFor(p.Address)
		if ierr != nil {
			return nil, ierr
		}
		if err := client.SetHeadTracking(p.Enabled); err != nil {
			return nil, &ipc.Error{Code: ipc.CodeInternal, Message: err.Error()}
		}
		return map[string]bool{"enabled": p.Enabled}, nil
	})

	// Spatial audio presents a virtual output sink and steers it from head
	// pose.
	//
	// The head-tracking calls below are almost certainly no-ops: the sensor
	// stream was measured to run regardless of them (docs/PROTOCOL.md). They
	// are kept because sending them is harmless and a future firmware may
	// honour them -- but the renderer does not depend on them, and their
	// failure is logged at debug rather than warned about, because a failure
	// here does not mean the feature is broken.
	s.Handle("set_spatial_audio", func(ctx context.Context, params json.RawMessage) (any, *ipc.Error) {
		var p struct {
			Address string `json:"address"`
			Enabled bool   `json:"enabled"`
		}
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, &ipc.Error{Code: ipc.CodeBadRequest, Message: err.Error()}
		}

		if !p.Enabled {
			if err := d.spatial.Disable(); err != nil {
				return nil, &ipc.Error{Code: ipc.CodeInternal, Message: err.Error()}
			}
			if client, ierr := d.aapClientFor(p.Address); ierr == nil {
				// Best effort: the renderer is already off, and failing here
				// would report an error for something that did work.
				if err := client.SetHeadTracking(false); err != nil {
					d.log.Debug("disabling head tracking", "err", err)
				}
			}
			d.broadcastState()
			return d.spatial.Status(), nil
		}

		// First enable on a machine derives the impulse responses, which takes
		// a few seconds; do it before touching the accessory so a failure
		// leaves head tracking as it was.
		if err := d.spatial.Enable(ctx); err != nil {
			d.broadcastState()
			return nil, &ipc.Error{Code: ipc.CodeInternal, Message: err.Error()}
		}
		if client, ierr := d.aapClientFor(p.Address); ierr == nil {
			if err := client.SetHeadTracking(true); err != nil {
				d.log.Debug("head tracking request failed", "err", err)
			}
		}
		d.broadcastState()
		return d.spatial.Status(), nil
	})

	s.Handle("set_device_level", func(ctx context.Context, params json.RawMessage) (any, *ipc.Error) {
		var p struct {
			Address string `json:"address"`
			Key     string `json:"key"`
			Value   int    `json:"value"`
		}
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, &ipc.Error{Code: ipc.CodeBadRequest, Message: err.Error()}
		}
		identifier, known := aap.LevelSettings[p.Key]
		if !known {
			return nil, &ipc.Error{Code: ipc.CodeBadRequest,
				Message: "unknown level setting " + strconv.Quote(p.Key)}
		}
		if p.Value < 0 || p.Value > 100 {
			return nil, &ipc.Error{Code: ipc.CodeBadRequest,
				Message: "value must be 0-100"}
		}
		client, ierr := d.aapClientFor(p.Address)
		if ierr != nil {
			return nil, ierr
		}
		if err := client.SetLevelSetting(identifier, p.Value); err != nil {
			return nil, &ipc.Error{Code: ipc.CodeInternal, Message: err.Error()}
		}
		d.mu.Lock()
		if rt := d.devices[strings.ToUpper(p.Address)]; rt != nil {
			if rt.levels == nil {
				rt.levels = make(map[string]int)
			}
			rt.levels[p.Key] = p.Value
		}
		d.mu.Unlock()
		d.broadcastState()
		return nil, nil
	})

	s.Handle("set_device_setting", func(ctx context.Context, params json.RawMessage) (any, *ipc.Error) {
		var p struct {
			Address string `json:"address"`
			Key     string `json:"key"`
			Enabled bool   `json:"enabled"`
		}
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, &ipc.Error{Code: ipc.CodeBadRequest, Message: err.Error()}
		}
		return d.setBoolSetting(p.Address, p.Key, p.Enabled)
	})

	s.Handle("connect_device", func(ctx context.Context, params json.RawMessage) (any, *ipc.Error) {
		return d.connectionCall(params, true)
	})

	s.Handle("disconnect_device", func(ctx context.Context, params json.RawMessage) (any, *ipc.Error) {
		return d.connectionCall(params, false)
	})

	s.Handle("set_audio_profile", func(ctx context.Context, params json.RawMessage) (any, *ipc.Error) {
		var p profileParams
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, &ipc.Error{Code: ipc.CodeBadRequest, Message: err.Error()}
		}
		var target audio.Profile
		switch p.Profile {
		case "a2dp":
			target = audio.ProfileA2DP
		case "hfp":
			target = audio.ProfileHFP
		default:
			return nil, &ipc.Error{Code: ipc.CodeBadRequest, Message: "profile must be a2dp or hfp"}
		}
		if err := d.audioCtl.SetProfile(ctx, p.Address, target); err != nil {
			return nil, &ipc.Error{Code: ipc.CodeNotSupported, Message: err.Error()}
		}
		go d.refreshAudioProfile(context.WithoutCancel(ctx), strings.ToUpper(p.Address))
		return nil, nil
	})

	s.Handle("rename_device", func(ctx context.Context, params json.RawMessage) (any, *ipc.Error) {
		var p renameParams
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, &ipc.Error{Code: ipc.CodeBadRequest, Message: err.Error()}
		}
		name := strings.TrimSpace(p.Name)
		if name == "" || len(name) > 64 {
			return nil, &ipc.Error{Code: ipc.CodeBadRequest, Message: "name must be 1-64 characters"}
		}
		client, ierr := d.aapClientFor(p.Address)
		if ierr != nil {
			return nil, ierr
		}
		if err := client.Rename(name); err != nil {
			return nil, &ipc.Error{Code: ipc.CodeInternal, Message: err.Error()}
		}
		return nil, nil
	})

	s.Handle("get_diagnostics", func(ctx context.Context, _ json.RawMessage) (any, *ipc.Error) {
		ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		checks := diagnostics.Run(ctx, d.deviceChecks())
		return map[string]any{"checks": checks}, nil
	})
}

// setBoolSetting writes one on/off accessory setting.
//
// The accessory echoes some settings when they change (the listening mode)
// but not others — most only appear in the dump that follows a fresh
// subscription. Verified on hardware that the writes take effect either
// way, so the value is recorded locally as soon as it is sent; the next
// session's dump re-synchronizes if a write was ever refused.
func (d *Daemon) setBoolSetting(address, key string, enabled bool) (any, *ipc.Error) {
	identifier, known := aap.BoolSettings[key]
	if !known {
		return nil, &ipc.Error{Code: ipc.CodeBadRequest,
			Message: "unknown setting " + strconv.Quote(key)}
	}
	client, ierr := d.aapClientFor(address)
	if ierr != nil {
		return nil, ierr
	}
	if err := client.SetBoolSetting(identifier, enabled); err != nil {
		return nil, &ipc.Error{Code: ipc.CodeInternal, Message: err.Error()}
	}

	value := "off"
	if enabled {
		value = "on"
	}
	d.mu.Lock()
	if rt := d.devices[strings.ToUpper(address)]; rt != nil {
		if rt.settings == nil {
			rt.settings = make(map[string]string)
		}
		rt.settings[key] = value
		if identifier == aap.SettingConversationAwareness {
			rt.convAwareness = value
		}
	}
	d.mu.Unlock()
	d.broadcastState()
	return nil, nil
}

// connectionCall handles connect_device / disconnect_device asynchronously;
// progress is visible through state events.
func (d *Daemon) connectionCall(params json.RawMessage, connect bool) (any, *ipc.Error) {
	var p addressParams
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, &ipc.Error{Code: ipc.CodeBadRequest, Message: err.Error()}
	}
	key := strings.ToUpper(p.Address)
	d.mu.Lock()
	rt := d.devices[key]
	if rt == nil {
		d.mu.Unlock()
		return nil, &ipc.Error{Code: ipc.CodeDeviceNotFound, Message: "unknown device " + p.Address}
	}
	if connect {
		rt.connecting = true
	}
	d.mu.Unlock()
	d.broadcastState()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		defer cancel()
		var err error
		if connect {
			err = d.bt.Connect(ctx, key)
		} else {
			err = d.bt.Disconnect(ctx, key)
		}
		if err != nil {
			d.log.Warn("connection call failed", "address", key, "connect", connect, "err", err)
			d.server.Broadcast("error", map[string]string{"message": err.Error()})
		}
		d.mu.Lock()
		if rt := d.devices[key]; rt != nil {
			rt.connecting = false
		}
		d.mu.Unlock()
		d.broadcastState()
	}()
	return nil, nil
}

// aapClientFor returns the live AAP client for a device.
func (d *Daemon) aapClientFor(address string) (*aap.Client, *ipc.Error) {
	key := strings.ToUpper(address)
	d.mu.Lock()
	defer d.mu.Unlock()
	rt := d.devices[key]
	if rt == nil {
		return nil, &ipc.Error{Code: ipc.CodeDeviceNotFound, Message: "unknown device " + address}
	}
	if rt.aapClient == nil {
		return nil, &ipc.Error{Code: ipc.CodeDeviceNotConnected,
			Message: "control channel is not established for " + address}
	}
	return rt.aapClient, nil
}

// deviceChecks builds per-device diagnostics rows.
func (d *Daemon) deviceChecks() []ipc.Check {
	d.mu.Lock()
	defer d.mu.Unlock()
	var checks []ipc.Check
	for _, rt := range d.devices {
		name := displayName(rt.bt)
		switch {
		case !rt.bt.Connected:
			checks = append(checks, ipc.Check{ID: "device_" + rt.bt.Address, Title: name,
				Status: "warn", Detail: "Paired but not connected."})
		case !rt.aapConnected:
			checks = append(checks, ipc.Check{ID: "device_" + rt.bt.Address, Title: name,
				Status: "warn",
				Detail: "Connected, but the control channel is not responding — battery and controls are unavailable. This can happen on very new models or firmware."})
		default:
			checks = append(checks, ipc.Check{ID: "device_" + rt.bt.Address, Title: name,
				Status: "ok", Detail: "Connected; control channel active."})
		}
	}
	return checks
}
