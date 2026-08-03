package spatial

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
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
	mu sync.Mutex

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
	return &Controller{log: log}
}

// Available reports whether the feature could run here, with a reason if not.
// Cheap enough to call whenever state is published.
func (c *Controller) Available() error {
	c.mu.Lock()
	if time.Since(c.prereqAt) > prereqTTL {
		c.mu.Unlock()
		err := CheckPrerequisites()
		c.mu.Lock()
		c.prereqErr, c.prereqAt = err, time.Now()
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
	return c.enabled && c.runner != nil && c.runner.Running() &&
		c.steerer != nil && c.steerer.Enabled()
}

// SinkName is the PipeWire node name of the virtual output the renderer
// presents. Applications and the desktop see this as an ordinary sink.
const SinkName = "auricle_spatial"

// Enable provisions if needed, starts the graph, and begins steering.
//
// First call on a machine takes a few seconds because the impulse responses
// are derived then; afterwards it is fast. Blocking is deliberate -- the
// caller decides whether to run it off the hot path.
func (c *Controller) Enable(ctx context.Context) error {
	c.mu.Lock()
	if c.enabled && c.runner != nil && c.runner.Running() {
		c.mu.Unlock()
		return nil
	}
	c.enabled = true
	c.unavail = nil
	c.prereqAt = time.Time{} // re-probe: the user may have just installed something
	c.mu.Unlock()

	if err := c.start(ctx); err != nil {
		c.mu.Lock()
		c.unavail = err
		c.mu.Unlock()
		// Tear down whatever came up, so a failure never leaves a half-built
		// graph or a stray sink behind.
		c.teardown()
		return err
	}
	return nil
}

func (c *Controller) start(ctx context.Context) error {
	paths, err := DefaultPaths()
	if err != nil {
		return err
	}
	if err := Provision(ctx, paths); err != nil {
		return err
	}

	runner := NewRunner(paths.Conf)
	graph, err := runner.Start(ctx)
	if err != nil {
		return err
	}

	panner, err := NewPanner(graph.Azimuths, StereoSpeakers)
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

	c.mu.Lock()
	c.runner, c.steerer = runner, steerer
	c.lastPose = time.Time{}
	c.mu.Unlock()

	c.log.Info("spatial audio enabled",
		"node", graph.Node, "directions", len(graph.Azimuths), "sink", SinkName)
	return nil
}

// Disable stops steering, centres the stage and shuts the graph down, which
// removes the virtual sink.
func (c *Controller) Disable() error {
	c.mu.Lock()
	c.enabled = false
	c.mu.Unlock()
	c.teardown()
	c.log.Info("spatial audio disabled")
	return nil
}

func (c *Controller) teardown() {
	c.mu.Lock()
	steerer, runner := c.steerer, c.runner
	c.steerer, c.runner = nil, nil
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

// Pose follows a head orientation. yaw is degrees of leftward rotation from
// the fusion filter. Calls while disabled are ignored, so the daemon can feed
// it unconditionally from the sensor stream.
func (c *Controller) Pose(yaw float64) {
	c.mu.Lock()
	steerer := c.steerer
	if !c.enabled || steerer == nil {
		c.mu.Unlock()
		return
	}
	c.lastPose = time.Now()
	c.mu.Unlock()

	if _, err := steerer.Update(yaw); err != nil {
		// Steering has stopped itself and recorded why. Remember the reason
		// but keep `enabled` set: the user still wants the feature, and the
		// graph may come back.
		c.mu.Lock()
		c.unavail = err
		c.mu.Unlock()
		c.log.Warn("spatial steering failed", "err", err)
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
	steerer := c.steerer
	c.mu.Unlock()
	if steerer != nil {
		if err := steerer.Recentre(); err != nil {
			c.log.Debug("recentring spatial stage", "err", err)
		}
	}
}

// Tick eases the stage back to centre when the pose stream goes quiet, and is
// meant to be called on a timer. Without it a dropped sensor connection would
// freeze the stage wherever it happened to be, which sounds broken and has no
// obvious cause from the user's side.
func (c *Controller) Tick() {
	c.mu.Lock()
	steerer, last := c.steerer, c.lastPose
	enabled := c.enabled
	c.mu.Unlock()

	if !enabled || steerer == nil || last.IsZero() {
		return
	}
	if time.Since(last) < Idle {
		return
	}
	if err := steerer.Recentre(); err != nil {
		c.log.Debug("recentring idle spatial stage", "err", err)
	}
	c.mu.Lock()
	// Only recentre once per quiet period.
	c.lastPose = time.Time{}
	c.mu.Unlock()
}

// Status describes the feature for the UI and diagnostics.
type Status struct {
	Enabled   bool   `json:"enabled"`
	Active    bool   `json:"active"`
	Available bool   `json:"available"`
	Sink      string `json:"sink,omitempty"`
	Reason    string `json:"reason,omitempty"`
	Fix       string `json:"fix,omitempty"`
}

// Status reports the current state, including why the feature is unavailable
// so the UI can say something useful rather than showing a dead switch.
func (c *Controller) Status() Status {
	s := Status{
		Enabled: c.Enabled(),
		Active:  c.Active(),
	}
	if s.Active {
		s.Sink = SinkName
	}
	err := c.Available()
	s.Available = err == nil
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
func (c *Controller) Close() error {
	c.mu.Lock()
	c.enabled = false
	c.mu.Unlock()
	c.teardown()
	return nil
}
