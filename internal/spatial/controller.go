package spatial

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"math"
	"slices"
	"sync"
	"time"
)

// Controller is the whole feature behind one object: provisioning, the graph
// process, and steering. The daemon holds one and calls Enable, Disable and
// Pose; everything else is internal.
//
// Kept as a facade deliberately. The renderer has four moving parts that must
// be torn down in the right order, and spreading that across the daemon's
// composition root is how half-stopped states appear -- a graph left running
// with nothing steering it, or a virtual sink lingering after the feature was
// switched off.
type Controller struct {
	mu             sync.Mutex
	op             sync.Mutex
	step           sync.Mutex
	preview        sync.Mutex
	cancelPreview  context.CancelFunc
	opts           Options
	profiles       []string
	timer          *time.Timer
	target         float64
	bank           string
	previousOutput string // owned by op, never touched by the sensor loop
	defaultOutput  bool

	log     *slog.Logger
	runner  *Runner
	steerer *Steerer

	// enabled is the user's intent, which survives failures. If the graph dies
	// we stop steering but remember that the feature should be on, so a later
	// retry restores it rather than silently leaving it off.
	enabled bool

	lastPose time.Time
	unavail  error

	// prereqAt/prereqErr cache the prerequisite probe. Status() is called on
	// every state broadcast, and CheckPrerequisites does half a dozen PATH
	// lookups and stats -- cheap individually, but not worth repeating at
	// broadcast rate while the daemon holds its lock.
	prereqAt  time.Time
	prereqErr error
}

// prereqTTL is how long a prerequisite probe is trusted. Long enough to keep
// it off the hot path, short enough that installing a missing package is
// noticed without restarting the daemon.
const prereqTTL = 30 * time.Second

// NewController returns a controller. It does not touch PipeWire or generate
// anything until Enable is called, so constructing one is free and safe on a
// machine that cannot support the feature.
func NewController(log *slog.Logger) *Controller {
	if log == nil {
		log = slog.Default()
	}
	return &Controller{log: log, opts: Options{Mode: "off", Layout: "stereo", HRTF: "default", Intensity: 100}}
}

// Available reports whether the feature could run here, with a reason if not.
// Cheap enough to call whenever state is published.
func (c *Controller) Available() error {
	c.mu.Lock()
	if time.Since(c.prereqAt) > prereqTTL {
		c.mu.Unlock()
		err := CheckPrerequisites()
		profiles := slices.Sorted(maps.Keys(Profiles()))
		c.mu.Lock()
		c.prereqErr, c.prereqAt, c.profiles = err, time.Now(), profiles
	}
	err, unavail := c.prereqErr, c.unavail
	c.mu.Unlock()

	if err != nil {
		return err
	}
	return unavail
}

// Enabled reports whether spatial audio is meant to be on.
func (c *Controller) Enabled() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.enabled
}

// Active reports whether audio is genuinely being spatialised right now,
// which is not the same as Enabled: the feature can be on while the graph is
// being rebuilt or after a failure.
func (c *Controller) Active() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.activeLocked()
}

func (c *Controller) activeLocked() bool {
	return c.enabled && c.runner != nil && c.runner.Running() && c.steerer != nil && c.steerer.Enabled()
}

// SinkName is the PipeWire node name of the virtual output the renderer
// presents. Applications and the desktop see this as an ordinary sink.
const SinkName = "auricle_spatial"

// Options describes a system-wide graph. Only the selected accessory can steer it.
type Options struct {
	Mode      string `json:"mode"`
	Address   string `json:"address,omitempty"`
	Output    string `json:"-"`
	Layout    string `json:"layout"`
	HRTF      string `json:"hrtf"`
	Intensity int    `json:"intensity"`
	EQ        [3]int `json:"eq"`
	AutoRoute bool   `json:"auto_route,omitempty"`
}

// Speakers returns the matching input slots from build-graph.py. Slot 4 is
// non-directional LFE, delayed and summed separately in the graph.
func Speakers(layout string) []Speaker {
	switch layout {
	case "stereo":
		return StereoSpeakers
	case "5.1":
		return []Speaker{{1, 30}, {2, -30}, {3, 0}, {5, 110}, {6, -110}}
	case "7.1":
		return []Speaker{{1, 30}, {2, -30}, {3, 0}, {5, 150}, {6, -150}, {7, 90}, {8, -90}}
	default:
		return nil
	}
}

func (o Options) Validate() error {
	if o.Mode != "off" && o.Mode != "fixed" && o.Mode != "tracked" {
		return errors.New("expected off, fixed or tracked mode")
	}
	if o.Intensity < 0 || o.Intensity > 100 {
		return errors.New("intensity must be 0–100")
	}
	for _, gain := range o.EQ {
		if gain < -6 || gain > 6 {
			return errors.New("EQ bands must be between -6 and +6 dB")
		}
	}
	if Speakers(o.Layout) == nil {
		return errors.New("expected stereo, 5.1 or 7.1 layout")
	}
	return nil
}

// Enable is the low-level entry point for a caller supplying calibrated poses.
func (c *Controller) Enable(ctx context.Context) error {
	return c.Configure(ctx, Options{Mode: "tracked", Layout: "stereo", HRTF: "default", Intensity: 100})
}

// Configure serializes changes from IPC clients. Preparation finishes before
// retiring a working graph, so an invalid personal profile cannot disrupt it.
func (c *Controller) Configure(ctx context.Context, opts Options) error {
	if err := opts.Validate(); err != nil {
		return err
	}
	c.op.Lock()
	defer c.op.Unlock()
	c.mu.Lock()
	current, steerer := c.opts, c.steerer
	c.mu.Unlock()
	if opts.Mode == "off" {
		c.disable(opts)
		return nil
	}
	// A flat EQ has no filters at all. Only crossing the bypass boundary
	// changes the topology. Other EQ edits use live mixer controls.
	eqEnabled := opts.EQ != [3]int{}
	sameGraph := current.Layout == opts.Layout && current.HRTF == opts.HRTF &&
		current.Output == opts.Output && (current.EQ != [3]int{}) == eqEnabled
	if sameGraph && c.Active() {
		if err := steerer.applyOutput(opts); err != nil {
			c.mu.Lock()
			c.unavail = err
			c.mu.Unlock()
			c.teardown()
			return err
		}
		c.mu.Lock()
		c.opts = opts
		if opts.Mode != "tracked" || opts.Address != current.Address {
			c.lastPose = time.Time{}
			c.target = 0
			c.scheduleLocked(0)
		}
		c.mu.Unlock()
		if opts.AutoRoute && !current.AutoRoute {
			c.routePlayback(ctx, opts.Output)
		} else if !opts.AutoRoute && current.AutoRoute {
			c.releaseRoute()
		}
		return nil
	}

	paths, err := DefaultPaths()
	if err == nil {
		err = provision(ctx, paths, opts.HRTF, opts.Layout, opts.Output, eqEnabled)
	}
	if err != nil && c.Active() {
		return err
	}
	// Rebuilding an EQ or a layout must not reclaim an output that
	// the listener changed manually while the renderer was running.
	route := opts.AutoRoute && (!current.AutoRoute || !c.Active() ||
		current.Output != opts.Output || c.previousOutput != "")
	c.teardown()
	c.mu.Lock()
	c.enabled, c.opts, c.unavail, c.prereqAt = true, opts, nil, time.Time{}
	c.mu.Unlock()
	if err == nil {
		err = c.start(ctx, paths, opts)
	}
	if err == nil && route {
		c.routePlayback(ctx, opts.Output)
	}
	if err != nil {
		c.mu.Lock()
		c.unavail = err
		c.mu.Unlock()
	}
	return err
}

func (c *Controller) start(ctx context.Context, paths *Paths, opts Options) error {
	runner := NewRunner(paths.Conf)
	graph, err := runner.Start(ctx)
	if err != nil {
		return err
	}

	panner, err := NewPanner(graph.Azimuths, Speakers(opts.Layout))
	if err != nil {
		_ = runner.Stop()
		return fmt.Errorf("bank from the running graph is unusable: %w", err)
	}

	conn, err := Dial(graph.Node)
	if err != nil {
		_ = runner.Stop()
		return err
	}

	steerer, err := NewSteerer(panner, conn)
	if err != nil {
		_ = conn.Close()
		_ = runner.Stop()
		return err
	}
	if err := steerer.Enable(); err != nil {
		_ = steerer.Stop()
		_ = runner.Stop()
		return err
	}

	if err := steerer.applyOutput(opts); err != nil {
		_ = steerer.Stop()
		_ = runner.Stop()
		return err
	}
	c.mu.Lock()
	c.runner, c.steerer, c.bank = runner, steerer, paths.Bank
	c.lastPose = time.Time{}
	c.mu.Unlock()

	c.log.Info("spatial audio enabled",
		"node", graph.Node, "directions", len(graph.Azimuths), "sink", SinkName)
	return nil
}

// Disable stops steering, centres the stage and shuts the graph down, which
// removes the virtual sink.
func (c *Controller) Disable() error {
	c.op.Lock()
	defer c.op.Unlock()
	c.mu.Lock()
	opts := c.opts
	c.mu.Unlock()
	opts.Mode = "off"
	c.disable(opts)
	return nil
}

func (c *Controller) disable(opts Options) {
	opts.AutoRoute = false
	c.mu.Lock()
	c.enabled, c.opts, c.unavail = false, opts, nil
	c.mu.Unlock()
	c.teardown()
	c.log.Info("spatial audio disabled")
}

func (c *Controller) teardown() {
	c.releaseRoute()
	c.mu.Lock()
	steerer, runner := c.steerer, c.runner
	c.steerer, c.runner = nil, nil
	if c.cancelPreview != nil {
		c.cancelPreview()
	}
	if c.timer != nil {
		c.timer.Stop()
		c.timer = nil
	}
	c.target, c.lastPose = 0, time.Time{}
	c.mu.Unlock()

	// Order matters: centre and release the controls before the graph they
	// belong to goes away, or the writes fail on a dying process.
	if steerer != nil {
		if err := steerer.Stop(); err != nil {
			c.log.Debug("stopping spatial steering", "err", err)
		}
	}
	if runner != nil {
		if err := runner.Stop(); err != nil {
			c.log.Debug("stopping spatial graph", "err", err)
		}
	}
}

// Pose is for calibrated callers with no selected accessory.
func (c *Controller) Pose(yaw float64) { c.PoseFrom("", yaw) }

// PoseFrom coalesces updates on the control path. No PipeWire write or
// process teardown runs on the Bluetooth reader goroutine.
func (c *Controller) PoseFrom(address string, yaw float64) {
	c.PoseAt(address, yaw, time.Now())
}

// PoseAt expires a delayed sample relative to capture, not delivery.
func (c *Controller) PoseAt(address string, yaw float64, at time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if age := time.Since(at); age < 0 || age >= Idle || at.Before(c.lastPose) {
		return
	}
	if !c.enabled || c.unavail != nil || c.steerer == nil || c.opts.Mode != "tracked" || address != c.opts.Address || math.IsNaN(yaw) || math.IsInf(yaw, 0) {
		return
	}
	c.lastPose = at
	c.target = wrap180(yaw)
	c.scheduleLocked(0)
}

func (c *Controller) scheduleLocked(delay time.Duration) {
	if c.timer == nil {
		c.timer = time.AfterFunc(delay, c.Tick)
	} else {
		c.timer.Reset(delay)
	}
}

// Tick interpolates motion between samples and smoothly returns to Fixed
// when poses expire. Only transitions or a pending expiry need a timer.
func (c *Controller) Tick() {
	c.step.Lock()
	defer c.step.Unlock()
	c.mu.Lock()
	st := c.steerer
	if !c.enabled || st == nil || c.unavail != nil {
		c.mu.Unlock()
		return
	}
	if time.Since(c.lastPose) >= Idle {
		c.target = 0
		c.lastPose = time.Time{}
	}
	target, last := c.target, c.lastPose
	c.mu.Unlock()
	actual, err := st.step(target, 3)
	c.mu.Lock()
	defer c.mu.Unlock()
	if st != c.steerer {
		return
	}
	if err != nil {
		c.unavail = err
		c.log.Warn("spatial steering failed", "err", err)
		// A new Configure may replace the graph before cleanup runs.
		go c.retireFailed(st)
		return
	}
	if last != c.lastPose || target != c.target {
		return
	}
	if math.Abs(wrap180(actual-float64(st.Sign())*target)) > 0.001 {
		c.scheduleLocked(10 * time.Millisecond)
	} else if !last.IsZero() {
		c.scheduleLocked(Idle - time.Since(last))
	}
}

func (c *Controller) retireFailed(st *Steerer) {
	c.op.Lock()
	defer c.op.Unlock()
	c.mu.Lock()
	retire := c.steerer == st
	c.mu.Unlock()
	if retire {
		c.teardown()
	}
}

// SetSign sets the yaw polarity, which is not stable across sessions because
// sensor data arrives primary-bud-first and the buds are mirror images. Call
// whenever the primary bud changes; an inverted stage moves with the head
// instead of staying put, which is worse than no head tracking.
func (c *Controller) SetSign(sign int) {
	c.mu.Lock()
	steerer := c.steerer
	c.mu.Unlock()
	if steerer != nil {
		steerer.SetSign(sign)
	}
}

// Recentre makes the wearer's current heading the new forward direction.
func (c *Controller) Recentre() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.steerer != nil {
		c.lastPose = time.Time{}
		c.target = 0
		c.scheduleLocked(0)
	}
}

// Status describes the feature for the UI and diagnostics.
type Status struct {
	Options
	Calibration   string   `json:"calibration,omitempty"`
	DefaultOutput bool     `json:"default_output"`
	Profiles      []string `json:"profiles"`
	Tracking      bool     `json:"tracking"`
	Enabled       bool     `json:"enabled"`
	Active        bool     `json:"active"`
	Available     bool     `json:"available"`
	Sink          string   `json:"sink,omitempty"`
	Reason        string   `json:"reason,omitempty"`
	Fix           string   `json:"fix,omitempty"`
}

// Status reports the current state, including why the feature is unavailable
// so the UI can say something useful rather than showing a dead switch.
func (c *Controller) Status() Status {
	err := c.Available()
	c.mu.Lock()
	s := Status{Options: c.opts, Enabled: c.enabled, Profiles: append([]string{}, c.profiles...)}
	s.Active = c.activeLocked()
	s.DefaultOutput = s.Active && c.defaultOutput
	// Runtime failures can be retried, including with another profile.
	s.Available = c.prereqErr == nil
	s.Tracking = s.Active && c.opts.Mode == "tracked" && time.Since(c.lastPose) < Idle
	c.mu.Unlock()
	if s.Active {
		s.Sink = SinkName
	}
	if err != nil {
		var missing *Missing
		if errors.As(err, &missing) {
			s.Reason, s.Fix = missing.What, missing.Fix
		} else {
			s.Reason = err.Error()
		}
	}
	return s
}

// Close shuts the feature down for daemon exit.
func (c *Controller) Close() error { return c.Disable() }
