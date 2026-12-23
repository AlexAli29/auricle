package spatial

import (
	"context"
	"os/exec"
	"strings"
	"time"
)

// A route is borrowed only from the selected AirPods. Do not move individual
// streams: explicit app targets and the filter's own playback must stay put.
func defaultSink(ctx context.Context) (string, error) {
	out, err := exec.CommandContext(ctx, "pactl", "get-default-sink").Output()
	return strings.TrimSpace(string(out)), err
}

// switchDefault bounds both discovery and asynchronous WirePlumber readback.
// A different target is a user choice and must not be overwritten.
func switchDefault(ctx context.Context, from, to string) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, 1200*time.Millisecond)
	defer cancel()
	name, err := defaultSink(ctx)
	if err != nil || name != from || from == "" {
		return false, err
	}
	if err := exec.CommandContext(ctx, "pactl", "set-default-sink", to).Run(); err != nil {
		return false, err
	}
	// A client may leave after set-default has committed. Finish readback
	// so the daemon can still restore the borrowed output on shutdown.
	readCtx, stop := context.WithTimeout(context.WithoutCancel(ctx), 600*time.Millisecond)
	defer stop()
	for {
		name, err = defaultSink(readCtx)
		if err != nil || name != from {
			return name == to, err
		}
		select {
		case <-readCtx.Done():
			return false, readCtx.Err()
		case <-time.After(40 * time.Millisecond):
		}
	}
}

// Called with op held, outside mu. Keep the renderer available for manual
// selection if Pulse compatibility is missing or another device is default.
func (c *Controller) routePlayback(ctx context.Context, output string) {
	if !strings.HasPrefix(output, "bluez_output.") {
		return
	}
	switched, err := switchDefault(ctx, output, SinkName)
	if err != nil {
		c.log.Warn("select spatial output manually", "err", err)
	}
	if switched {
		c.previousOutput = output
	}
	c.readRoute(ctx)
}

func (c *Controller) readRoute(ctx context.Context) bool {
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	name, err := defaultSink(ctx)
	active := err == nil && name == SinkName
	if err == nil && !active {
		c.previousOutput = ""
	}
	c.mu.Lock()
	changed := c.defaultOutput != active
	c.defaultOutput = active
	c.mu.Unlock()
	return changed
}

// RefreshRoute observes manual changes without reasserting our preference.
func (c *Controller) RefreshRoute(ctx context.Context) bool {
	if !c.op.TryLock() {
		return false
	}
	defer c.op.Unlock()
	c.mu.Lock()
	check := c.opts.AutoRoute && c.activeLocked()
	c.mu.Unlock()
	return check && c.readRoute(ctx)
}

func (c *Controller) releaseRoute() {
	if c.previousOutput != "" {
		if _, err := switchDefault(context.Background(), SinkName, c.previousOutput); err != nil {
			c.log.Warn("could not restore Bluetooth output", "err", err)
		}
		c.previousOutput = ""
	}
	c.mu.Lock()
	c.defaultOutput = false
	c.mu.Unlock()
}
