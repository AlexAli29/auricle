package daemon

import (
	"context"
	"strings"
	"time"

	"github.com/AlexAli29/auricle/internal/bluetooth"
)

// reconcileDevices also removes entries missed during signal bursts. A
// cached, no longer paired address must not remain eligible for commands.
func (d *Daemon) reconcileDevices(ctx context.Context, devices []bluetooth.Device) {
	present := make(map[string]bool, len(devices))
	for _, dev := range devices {
		present[strings.ToUpper(dev.Address)] = true
		d.handleDeviceUpdate(ctx, dev)
	}
	var gone []bluetooth.Device
	d.mu.Lock()
	for key, rt := range d.devices {
		if !present[key] {
			gone = append(gone, rt.bt)
		}
	}
	d.mu.Unlock()
	for _, dev := range gone {
		d.handleDeviceRemoved(dev)
	}
}

func (d *Daemon) tryAutoConnect(ctx context.Context, now time.Time) {
	if ctx.Err() != nil || !d.store.Get().AutoConnect {
		return
	}
	d.mu.Lock()
	key, rt := d.reserveAutoConnect(now)
	d.mu.Unlock()
	if rt == nil {
		return
	}
	d.broadcastState()
	go d.changeConnection(ctx, key, rt, true)
}

// Only pick an unambiguous target. At most three attempts per disconnection,
// since the user may have deliberately switched hosts. Caller holds d.mu.
func (d *Daemon) reserveAutoConnect(now time.Time) (string, *deviceRuntime) {
	if len(d.devices) == 1 {
		for key, rt := range d.devices {
			if !rt.bt.Paired || rt.bt.Connected || rt.connecting || d.manualDisconnect[key] || rt.autoAttempts >= 3 || now.Before(rt.nextAttempt) {
				break
			}
			rt.connecting = true
			rt.autoAttempts++
			rt.nextAttempt = now.Add(time.Duration(rt.autoAttempts) * 15 * time.Second)
			return key, rt
		}
	}
	return "", nil
}

func (d *Daemon) changeConnection(ctx context.Context, key string, rt *deviceRuntime, connect bool) {
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	d.mu.Lock()
	eligible := d.devices[key] == rt && rt.bt.Paired && connect != d.manualDisconnect[key]
	d.mu.Unlock()
	if !eligible {
		return
	}
	var err error
	if connect {
		err = d.bt.Connect(ctx, key)
	} else {
		err = d.bt.Disconnect(ctx, key)
	}
	if err != nil && ctx.Err() != context.Canceled {
		d.log.Warn("connection call failed", "address", key, "connect", connect, "err", err)
		d.server.Broadcast("error", map[string]string{"address": key, "message": err.Error()})
	}
	d.mu.Lock()
	if d.devices[key] == rt && connect {
		rt.connecting = false
	}
	d.mu.Unlock()
	d.broadcastState()
}
