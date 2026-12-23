package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/AlexAli29/auricle/internal/airpods/aap"
	"github.com/AlexAli29/auricle/internal/audio"
	"github.com/AlexAli29/auricle/internal/headtrack"
	"github.com/AlexAli29/auricle/internal/ipc"
	"github.com/AlexAli29/auricle/internal/spatial"
)

// parseSpatial merges patches onto the current graph. In particular, an
// explicit zero is a dry mix, and missing intensity preserves the old mix.
func parseSpatial(raw json.RawMessage, current spatial.Options) (spatial.Options, error) {
	var p struct {
		Enabled   *bool           `json:"enabled"`
		Mode      string          `json:"mode"`
		Address   string          `json:"address"`
		HRTF      string          `json:"hrtf"`
		Layout    string          `json:"layout"`
		Intensity *int            `json:"intensity"`
		EQ        json.RawMessage `json:"eq"`
		AutoRoute *bool           `json:"auto_route"`
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		return current, err
	}
	if p.Mode != "" {
		current.Mode = p.Mode
		if p.Enabled != nil && *p.Enabled != (p.Mode != "off") {
			return current, errors.New("enabled conflicts with mode")
		}
	} else if p.Enabled != nil {
		// GTK 0.x only knows the boolean. Use fixed until the wearer opts in.
		if !*p.Enabled {
			current.Mode = "off"
		} else if current.Mode == "off" {
			current.Mode = "fixed"
		}
	} else if p.Intensity == nil && p.EQ == nil && p.Layout == "" && p.HRTF == "" && p.AutoRoute == nil {
		return current, errors.New("no spatial setting supplied")
	}
	if p.Address != "" {
		if !strings.EqualFold(current.Address, p.Address) {
			current.AutoRoute = false
		}
		current.Address = strings.ToUpper(p.Address)
	}
	if p.AutoRoute != nil {
		current.AutoRoute = *p.AutoRoute
	}
	if current.Mode == "off" {
		current.AutoRoute = false
	} else if current.AutoRoute && current.Address == "" {
		return current, errors.New("automatic routing requires a selected device")
	}
	if p.HRTF != "" {
		current.HRTF = p.HRTF
	}
	if p.Layout != "" {
		current.Layout = p.Layout
	}
	if p.Intensity != nil {
		current.Intensity = *p.Intensity
	}
	if p.EQ != nil {
		// Reject nulls and extra values. Decoding into [3]int would silently
		// accept both and pad or truncate the user's settings.
		var bands []*int
		if err := json.Unmarshal(p.EQ, &bands); err != nil || len(bands) != 3 {
			return current, errors.New("eq requires three integer gains")
		}
		for i, gain := range bands {
			if gain == nil {
				return current, errors.New("eq gains cannot be null")
			}
			current.EQ[i] = *gain
		}
	}
	if current.Mode == "tracked" && current.Address == "" {
		return current, errors.New("tracked mode needs a device address")
	}
	return current, current.Validate()
}

func (d *Daemon) registerSpatial(s *ipc.Server) {
	s.Handle("set_spatial_audio", func(ctx context.Context, params json.RawMessage) (any, *ipc.Error) {
		d.spatialMu.Lock()
		defer d.spatialMu.Unlock()
		if ctx.Err() != nil {
			return nil, &ipc.Error{Code: ipc.CodeInternal, Message: ctx.Err().Error()}
		}
		old := d.spatial.Status()
		opts, err := parseSpatial(params, old.Options)
		if err != nil {
			return nil, &ipc.Error{Code: ipc.CodeBadRequest, Message: err.Error()}
		}
		if opts.Mode == "tracked" {
			if _, ierr := d.aapClientFor(opts.Address); ierr != nil {
				return nil, ierr
			}
		}
		if opts.Mode != "off" && opts.Address != "" {
			if ierr := d.connectedAudioDevice(opts.Address); ierr != nil {
				return nil, ierr
			}
			opts.Output, err = audio.BlueZSink(ctx, opts.Address)
			if err != nil {
				return nil, &ipc.Error{Code: ipc.CodeDeviceNotConnected, Message: err.Error()}
			}
		}
		if err := d.spatial.Configure(ctx, opts); err != nil {
			if old.Mode == "tracked" && !d.spatial.Active() {
				d.requestMotion(old.Address, false)
			}
			d.broadcastState()
			return nil, &ipc.Error{Code: ipc.CodeInternal, Message: err.Error()}
		}
		if old.Mode == "tracked" && (opts.Mode != "tracked" || old.Address != opts.Address) {
			d.requestMotion(old.Address, false)
		}
		if opts.Mode == "tracked" {
			d.mu.Lock()
			rt := d.devices[opts.Address]
			stale := rt == nil || time.Since(rt.headAt) >= spatial.Idle
			d.mu.Unlock()
			if old.Mode != "tracked" || opts.Address != old.Address || !old.Active || stale {
				d.requestMotion(opts.Address, true)
			}
		}
		d.broadcastState()
		return d.spatialStatus(), nil
	})

	s.Handle("spatial_test", func(ctx context.Context, params json.RawMessage) (any, *ipc.Error) {
		var p struct {
			Kind string `json:"kind"`
		}
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, &ipc.Error{Code: ipc.CodeBadRequest, Message: err.Error()}
		}
		if p.Kind != "left" && p.Kind != "right" && p.Kind != "demo" && p.Kind != "ab" {
			return nil, &ipc.Error{Code: ipc.CodeBadRequest, Message: "expected left, right, demo or ab"}
		}
		state := d.spatial.Status()
		if ierr := d.connectedAudioDevice(state.Address); ierr != nil {
			return nil, ierr
		}
		output, err := audio.BlueZSink(ctx, state.Address)
		if err != nil || output != state.Output {
			return nil, &ipc.Error{Code: ipc.CodeDeviceNotConnected, Message: "Bluetooth output changed, select a spatial mode again"}
		}
		if err := d.spatial.PlayTest(ctx, p.Kind, output); err != nil {
			return nil, &ipc.Error{Code: ipc.CodeInternal, Message: err.Error()}
		}
		return map[string]string{"kind": p.Kind}, nil
	})
	s.Handle("spatial_calibrate", func(_ context.Context, params json.RawMessage) (any, *ipc.Error) {
		var p struct {
			Address string `json:"address"`
			Action  string `json:"action"`
		}
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, &ipc.Error{Code: ipc.CodeBadRequest, Message: err.Error()}
		}
		d.spatialMu.Lock()
		defer d.spatialMu.Unlock()
		key := strings.ToUpper(p.Address)
		state := d.spatial.Status()
		if !state.Active || state.Mode != "tracked" || key != state.Address {
			return nil, &ipc.Error{Code: ipc.CodeBadRequest, Message: "enable tracked mode for this device first"}
		}
		d.mu.Lock()
		rt := d.devices[key]
		if rt == nil || rt.fusion == nil || time.Since(rt.headAt) >= spatial.Idle {
			d.mu.Unlock()
			return nil, &ipc.Error{Code: ipc.CodeDeviceNotConnected, Message: "no fresh head sample"}
		}
		err := rt.fusion.Calibrate(p.Action)
		d.mu.Unlock()
		if err != nil {
			return nil, &ipc.Error{Code: ipc.CodeBadRequest, Message: err.Error()}
		}
		return map[string]string{"action": p.Action}, nil
	})
}

// A successful write alone does not mean tracking is active. Only fresh
// calibrated observations can move the stage.
func (d *Daemon) requestMotion(key string, enabled bool) {
	if client, ierr := d.aapClientFor(key); ierr == nil {
		if err := client.SetHeadTracking(enabled); err != nil {
			d.log.Warn("motion request failed", "enabled", enabled, "err", err)
		}
	}
	if !enabled {
		d.mu.Lock()
		if rt := d.devices[key]; rt != nil {
			invalidateSensors(rt)
		}
		d.mu.Unlock()
	}
}

// Bluetooth delivers bursts. Integrate the sensor's actual intervals and
// separately estimate age on the host. Never extend freshness by replaying
// buffered samples. A clock reset, long stall or real sample gap breaks fusion.
func (rt *deviceRuntime) sampleInterval(arrived time.Time, stamp uint64) float64 {
	dt := 40 * time.Millisecond
	at := arrived
	if !rt.headAt.IsZero() {
		dt = arrived.Sub(rt.headAt)
		if dt < time.Second && stamp != 0 && rt.sensorNS != 0 {
			if stamp <= rt.sensorNS || stamp-rt.sensorNS > uint64(spatial.Idle) {
				dt = 0
			} else {
				dt = time.Duration(stamp - rt.sensorNS)
				// Allow slight drift between clocks while draining short bursts.
				if predicted := rt.headAt.Add(dt + dt/200); predicted.Before(arrived) {
					at = predicted
				}
			}
		}
	}
	rt.headAt, rt.sensorNS = at, stamp
	return dt.Seconds()
}

// updateHeadLocked consumes d.mu.
func (d *Daemon) updateHeadLocked(rt *deviceRuntime, key string, sample [6]int16, raw string, seq uint64, head *aap.HeadSample) {
	now := head.ReceivedAt
	if now.IsZero() {
		now = time.Now()
	}
	if rt.fusion == nil {
		rt.fusion = headtrack.New(1, headtrack.DefaultYawScale)
	}
	dt := rt.sampleInterval(now, head.SensorNS)
	now = rt.headAt
	rate, ok := head.YawRate()
	var pose headtrack.Orientation
	if ok {
		pose = rt.fusion.UpdateRate(sample, rate, dt)
	} else {
		invalidateSensors(rt)
	}
	calibration := "waiting"
	if rt.fusion != nil {
		calibration = rt.fusion.Calibration()
	}
	d.mu.Unlock()
	pose.Calibrated = pose.Calibrated && time.Since(now) < spatial.Idle
	if pose.Calibrated {
		d.spatial.PoseAt(key, pose.Yaw, now)
	}
	d.server.Broadcast("head", map[string]any{
		"address": key, "seq": seq, "axes": sample, "raw": raw,
		"pitch": round1(pose.Pitch), "roll": round1(pose.Roll),
		"yaw": round1(pose.Yaw), "still": pose.Still,
		"calibrated": pose.Calibrated, "calibration": calibration, "interval_ms": round1(dt * 1000),
		"sensor_seq": head.Sequence, "yaw_rate": rate, "queue_ms": round1(time.Since(now).Seconds() * 1000),
	})
}

// Read the low-rate guide from the same device and time bound as calibration.
func (d *Daemon) spatialStatus() spatial.Status {
	st := d.spatial.Status()
	if st.Active && st.Mode == "tracked" {
		st.Calibration = "waiting"
		d.mu.Lock()
		if rt := d.devices[st.Address]; rt != nil && rt.fusion != nil && time.Since(rt.headAt) < spatial.Idle {
			st.Calibration = rt.fusion.Calibration()
		}
		d.mu.Unlock()
		st.Tracking = st.Tracking && st.Calibration == "calibrated"
	}
	return st
}

// Clients such as the bar do not consume high-rate head events. Publish
// changes of tracking and default output even when no battery event arrives.
func (d *Daemon) observeSpatial(ctx context.Context) {
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	var lastTracking, lastActive bool
	var stage string
	var nextCheck time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if !d.spatial.Enabled() {
				lastTracking, lastActive = false, false
				continue
			}
			st := d.spatialStatus()
			if st.Active && st.AutoRoute && d.connectedAudioDevice(st.Address) != nil {
				// Do not leave system playback routed to a missing device.
				d.spatialMu.Lock()
				if current := d.spatial.Status(); current.AutoRoute && current.Address == st.Address && d.connectedAudioDevice(st.Address) != nil {
					if err := d.spatial.Disable(); err != nil {
						d.log.Warn("disabling disconnected spatial output", "err", err)
					}
				}
				d.spatialMu.Unlock()
				d.broadcastState()
				continue
			}
			changed := false
			if st.AutoRoute && time.Now().After(nextCheck) {
				changed = d.spatial.RefreshRoute(ctx)
				nextCheck = time.Now().Add(2 * time.Second)
			}
			if changed || stage != st.Calibration || lastTracking != st.Tracking || lastActive != st.Active {
				d.broadcastState()
			}
			stage, lastTracking, lastActive = st.Calibration, st.Tracking, st.Active
		}
	}
}
