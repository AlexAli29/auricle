// Package audio inspects and switches Bluetooth card profiles (A2DP vs
// HFP/headset).
//
// PipeWire exposes no stable external control API, so this shells out to the
// session tooling: wpctl/pw-dump on PipeWire systems (the primary target),
// falling back to pactl on PulseAudio systems. Both are thin, replaceable
// backends behind one interface.
package audio

import (
	"context"
	"log/slog"
	"os/exec"
	"strings"
)

// Profile is a simplified Bluetooth audio profile.
type Profile string

const (
	ProfileA2DP    Profile = "a2dp"
	ProfileHFP     Profile = "hfp"
	ProfileUnknown Profile = "unknown"
)

// backend abstracts one audio-server CLI.
type backend interface {
	// current returns the active profile for the device address.
	current(ctx context.Context, address string) (Profile, error)
	// set switches the device to the best matching profile.
	set(ctx context.Context, address string, p Profile) error
	name() string
}

// Controller reads and sets Bluetooth card profiles.
type Controller struct {
	log *slog.Logger
	be  backend
}

// NewController picks the best available backend for this system.
func NewController(log *slog.Logger) *Controller {
	c := &Controller{log: log}
	switch {
	case havePath("pw-dump") && havePath("wpctl"):
		c.be = &pipewireBackend{log: log}
	case havePath("pactl"):
		c.be = &pactlBackend{log: log}
	default:
		log.Warn("no audio CLI found (wpctl/pw-dump or pactl); profile control disabled")
	}
	if c.be != nil {
		log.Debug("audio backend selected", "backend", c.be.name())
	}
	return c
}

// Available reports whether profile control works on this system.
func (c *Controller) Available() bool { return c.be != nil }

// CurrentProfile returns the device's active profile, or ProfileUnknown.
func (c *Controller) CurrentProfile(ctx context.Context, address string) Profile {
	if c.be == nil {
		return ProfileUnknown
	}
	p, err := c.be.current(ctx, address)
	if err != nil {
		c.log.Debug("reading audio profile", "backend", c.be.name(), "err", err)
		return ProfileUnknown
	}
	return p
}

// SetProfile switches the device's card profile.
func (c *Controller) SetProfile(ctx context.Context, address string, p Profile) error {
	if c.be == nil {
		return errNoBackend
	}
	return c.be.set(ctx, address, p)
}

type noBackendError struct{}

func (noBackendError) Error() string {
	return "audio profile control unavailable (need wpctl+pw-dump or pactl)"
}

var errNoBackend = noBackendError{}

func havePath(bin string) bool {
	_, err := exec.LookPath(bin)
	return err == nil
}

// classifyProfile maps concrete profile names ("a2dp-sink", "a2dp-sink-sbc",
// "headset-head-unit", ...) onto the simplified Profile.
func classifyProfile(name string) Profile {
	n := strings.ToLower(name)
	switch {
	case strings.Contains(n, "a2dp"):
		return ProfileA2DP
	case strings.Contains(n, "headset") || strings.Contains(n, "handsfree") ||
		strings.Contains(n, "hfp") || strings.Contains(n, "hsp"):
		return ProfileHFP
	default:
		return ProfileUnknown
	}
}

// addrToken converts "F4:33:B7:2C:CE:20" into the "F4_33_B7_2C_CE_20" form
// used in bluez card/device names.
func addrToken(address string) string {
	return strings.ReplaceAll(strings.ToUpper(address), ":", "_")
}
