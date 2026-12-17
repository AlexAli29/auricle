package daemon

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/AlexAli29/auricle/internal/airpods/aap"
	"github.com/AlexAli29/auricle/internal/ipc"
)

// A workout belongs to a single socket and AAP session. Never persist
// measurements or automatically resume capture after a transport loss.
type workout struct {
	owner   context.Context
	detach  func() bool
	service byte
	started time.Time
	last    time.Time
	counter byte
}

type heartEvent struct {
	Address   string `json:"address"`
	BPM       byte   `json:"bpm"`
	Quality   string `json:"quality"`
	Timestamp int64  `json:"timestamp_ms"`
}

func (rt *deviceRuntime) clearWorkout() {
	if rt.workout != nil {
		rt.workout.detach()
		rt.workout = nil
	}
}

// Only an observation from the active sensor can update the BPM display.
// A device acknowledgement, descriptor or startup report is not a reading.
func (rt *deviceRuntime) heartReport(key string, s *aap.HeartSample) (context.Context, heartEvent) {
	w := rt.workout
	if w == nil || rt.heartDisabled || s.Service != w.service || s.ReceivedAt.Before(w.started) ||
		(rt.ear.Primary != "in_ear" && rt.ear.Secondary != "in_ear") ||
		(!w.last.IsZero() && (s.ReceivedAt.Sub(w.last) < 400*time.Millisecond ||
			(w.service == aap.HeartRateV2 && w.counter == s.Counter && s.ReceivedAt.Sub(w.last) < 2*time.Second))) {
		return nil, heartEvent{}
	}
	quality := "unknown"
	if s.Service == aap.HeartRateV2 {
		// Empirical v2 lock threshold. Do not store warm-up readings.
		if s.Confidence < 128 {
			return nil, heartEvent{}
		}
		quality = "good"
	}
	w.last, w.counter = s.ReceivedAt, s.Counter
	return w.owner, heartEvent{Address: key, BPM: s.BPM, Quality: quality, Timestamp: s.ReceivedAt.UnixMilli()}
}

func (d *Daemon) setHeartRate(ctx context.Context, params json.RawMessage) (any, *ipc.Error) {
	var p struct {
		Address string `json:"address"`
		Enabled *bool  `json:"enabled"`
	}
	if json.Unmarshal(params, &p) != nil || p.Enabled == nil || p.Address == "" {
		return nil, &ipc.Error{Code: ipc.CodeBadRequest, Message: "address and enabled are required"}
	}
	key := strings.ToUpper(p.Address)
	var err *ipc.Error
	if *p.Enabled {
		err = d.startWorkout(key, ctx)
	} else {
		err = d.stopWorkout(key, ctx)
	}
	if err != nil {
		return nil, err
	}
	return map[string]bool{"enabled": *p.Enabled}, nil
}

func (d *Daemon) startWorkout(key string, ctx context.Context) *ipc.Error {
	d.workoutMu.Lock()
	defer d.workoutMu.Unlock()
	d.mu.Lock()
	rt := d.devices[key]
	switch {
	case rt == nil || !rt.bt.Paired:
		d.mu.Unlock()
		return &ipc.Error{Code: ipc.CodeDeviceNotFound, Message: "paired device required"}
	case !rt.bt.Connected || !rt.aapConnected || rt.aapClient == nil:
		d.mu.Unlock()
		return &ipc.Error{Code: ipc.CodeDeviceNotConnected, Message: "connect the accessory first"}
	case !rt.model.Caps.HeartRate || rt.heartService == 0:
		d.mu.Unlock()
		return &ipc.Error{Code: ipc.CodeNotSupported, Message: "no heart-rate sensor descriptor on this connection"}
	case rt.heartDisabled:
		d.mu.Unlock()
		return &ipc.Error{Code: ipc.CodeNotSupported, Message: "heart rate is disabled on the accessory"}
	case rt.ear.Primary != "in_ear" && rt.ear.Secondary != "in_ear":
		d.mu.Unlock()
		return &ipc.Error{Code: ipc.CodeBadRequest, Message: "wear at least one AirPod"}
	case rt.workout != nil:
		d.mu.Unlock()
		return &ipc.Error{Code: ipc.CodeBadRequest, Message: "workout already active"}
	}
	client, service := rt.aapClient, rt.heartService
	d.mu.Unlock()
	if err := client.SetHeartRate(service, true); err != nil {
		return &ipc.Error{Code: ipc.CodeInternal, Message: err.Error()}
	}
	d.mu.Lock()
	if d.devices[key] != rt || rt.aapClient != client || rt.heartDisabled || ctx.Err() != nil {
		d.mu.Unlock()
		if err := client.SetHeartRate(service, false); err != nil {
			d.log.Debug("closing interrupted workout", "err", err)
		}
		return &ipc.Error{Code: ipc.CodeDeviceNotConnected, Message: "workout interrupted"}
	}
	w := &workout{owner: ctx, service: service, started: time.Now()}
	w.detach = context.AfterFunc(ctx, func() { d.stopWorkout(key, ctx) })
	rt.workout = w
	d.mu.Unlock()
	d.broadcastState()
	return nil
}

func (d *Daemon) stopWorkout(key string, ctx context.Context) *ipc.Error {
	d.workoutMu.Lock()
	defer d.workoutMu.Unlock()
	d.mu.Lock()
	rt := d.devices[key]
	if rt == nil || rt.workout == nil {
		d.mu.Unlock()
		return nil
	}
	if rt.workout.owner.Done() != ctx.Done() {
		d.mu.Unlock()
		return &ipc.Error{Code: ipc.CodeBadRequest, Message: "another client owns the workout"}
	}
	client, service := rt.aapClient, rt.workout.service
	rt.clearWorkout()
	d.mu.Unlock()
	d.broadcastState()
	if err := client.SetHeartRate(service, false); err != nil {
		d.log.Warn("cannot stop accessory sensor", "err", err)
		return &ipc.Error{Code: ipc.CodeInternal, Message: err.Error()}
	}
	return nil
}
