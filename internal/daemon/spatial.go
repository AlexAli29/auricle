package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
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
	} else if p.Intensity == nil && p.EQ == nil && p.Layout == "" && p.HRTF == "" {
		return current, errors.New("no spatial setting supplied")
	}
	if p.Address != "" {
		current.Address = strings.ToUpper(p.Address)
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
	var updates sync.Mutex
	s.Handle("set_spatial_audio", func(ctx context.Context, params json.RawMessage) (any, *ipc.Error) {
		updates.Lock()
		defer updates.Unlock()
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
			d.broadcastState()
			return nil, &ipc.Error{Code: ipc.CodeInternal, Message: err.Error()}
		}
		// This firmware may stream without a request. A failed write never
		// counts as proof of tracking: the graph stays fixed until calibration.
		request := func(addr string, on bool) {
			if client, ierr := d.aapClientFor(addr); ierr == nil {
				if err := client.SetHeadTracking(on); err != nil {
					d.log.Debug("sensor request failed", "err", err)
				}
			}
		}
		if old.Mode == "tracked" && (opts.Mode != "tracked" || old.Address != opts.Address) {
			request(old.Address, false)
		}
		if opts.Mode == "tracked" && (old.Mode != "tracked" || opts.Address != old.Address || !old.Active) {
			request(opts.Address, true)
		}
		d.broadcastState()
		return d.spatial.Status(), nil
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
		key := strings.ToUpper(p.Address)
		state := d.spatial.Status()
		if !state.Active || state.Mode != "tracked" || key != state.Address {
			return nil, &ipc.Error{Code: ipc.CodeBadRequest, Message: "enable tracked mode for this device first"}
		}
		d.mu.Lock()
		rt := d.devices[key]
		if rt == nil || rt.fusion == nil || time.Since(rt.headAt) > spatial.Idle {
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

// updateHeadLocked consumes d.mu. Use monotonic arrival intervals, never the
// age of the last IPC broadcast or a guessed rate derived from tilt axes.
func (d *Daemon) updateHeadLocked(rt *deviceRuntime, key string, sample [6]int16, raw string, seq uint64, head *aap.HeadSample) {
	now := head.ReceivedAt
	if now.IsZero() {
		now = time.Now()
	}
	if rt.fusion == nil {
		rt.fusion = headtrack.New(1, headtrack.DefaultYawScale)
	}
	dt := 0.04
	if !rt.headAt.IsZero() {
		dt = now.Sub(rt.headAt).Seconds()
	}
	rate, ok := head.YawRate()
	var pose headtrack.Orientation
	if ok {
		pose = rt.fusion.UpdateRate(sample, rate, dt)
		rt.headAt = now
	} else {
		rt.fusion = nil
		rt.headAt = time.Time{}
	}
	d.mu.Unlock()
	pose.Calibrated = pose.Calibrated && time.Since(now) < spatial.Idle
	if pose.Calibrated {
		d.spatial.PoseFrom(key, pose.Yaw)
	}
	d.server.Broadcast("head", map[string]any{
		"address": key, "seq": seq, "axes": sample, "raw": raw,
		"pitch": round1(pose.Pitch), "roll": round1(pose.Roll),
		"yaw": round1(pose.Yaw), "still": pose.Still,
		"calibrated": pose.Calibrated, "interval_ms": round1(dt * 1000),
		"sensor_seq": head.Sequence, "yaw_rate": rate, "queue_ms": round1(time.Since(now).Seconds() * 1000),
	})
}
