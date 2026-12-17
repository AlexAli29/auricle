package spatial

import (
	"errors"
	"fmt"
	"math"
	"sync"
	"time"
)

// Conn writes control values into the running filter graph.
//
// An interface so the steering logic can be tested without PipeWire: the
// parts that go wrong here are bookkeeping (which gains changed, what the
// sign is, what happens after a failure), not the transport.
type Conn interface {
	// Write sets every named control. Implementations should send them as one
	// batch; a partial write leaves the stage in a pose that was never asked
	// for.
	Write(gains []Gain) error

	// Close releases the connection. Further Writes must fail.
	Close() error
}

// Yaw sign. Which direction the accessory reports a turn in is not stable
// across sessions: sensor data arrives primary-bud-first and the two buds are
// mirror images, so polarity inverts when the primary bud swaps (see
// docs/PROTOCOL.md). An inverted stage moves *with* the head instead of
// staying put, which is more disorienting than no head tracking at all, so
// the sign is explicit and never assumed.
const (
	SignNormal   = 1
	SignInverted = -1
)

// steerEpsilon is the gain change below which a write is skipped. One part in
// a thousand is far below audibility and removes almost all traffic while the
// head is still.
const steerEpsilon = 1e-3

// maxStep limits how far the stage may move in a single update, in degrees.
// A pose that jumps -- a stalled sensor stream resuming, or a re-centre --
// would otherwise cause an audible click as the crossfade snaps. At 25 Hz
// this still allows 250 deg/s, faster than a head turns.
const maxStep = 10.0

// Steerer converts head poses into graph writes.
//
// Safe for concurrent use: the daemon publishes poses from its read pump
// while enable/disable arrives from IPC.
type Steerer struct {
	mu      sync.Mutex
	panner  *Panner
	conn    Conn
	sign    int
	enabled bool
	mix     int
	eq      [3]int

	// current is the stage angle actually written, which lags the requested
	// pose while rate limiting catches up.
	current float64
	have    bool

	// failed records why steering stopped, so the daemon can report a reason
	// instead of the feature silently doing nothing.
	failed error
}

// NewSteerer returns a steerer that writes through conn. It takes ownership
// of conn and closes it on Stop.
func NewSteerer(panner *Panner, conn Conn) (*Steerer, error) {
	if panner == nil {
		return nil, errors.New("nil panner")
	}
	if conn == nil {
		return nil, errors.New("nil conn")
	}
	return &Steerer{panner: panner, conn: conn, sign: SignNormal, mix: 100}, nil
}

// SetSign sets the yaw polarity. Call whenever the primary bud changes.
func (s *Steerer) SetSign(sign int) {
	if sign != SignNormal && sign != SignInverted {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	// Only the sign changes. Leaving `current` alone is what makes the move
	// gradual: the next pose resolves to the mirrored angle, and the rate
	// limit in Update walks the stage there over several updates instead of
	// snapping across.
	s.sign = sign
}

// Sign reports the current yaw polarity.
func (s *Steerer) Sign() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sign
}

// Enable starts steering and centres the stage. Enabling is what writes the
// initial pose, so a freshly loaded graph is put into a known state rather
// than left at whatever its config defaults were.
func (s *Steerer) Enable() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.failed != nil {
		return s.failed
	}
	s.enabled = true
	s.panner.Reset()
	s.current, s.have = 0, true
	return s.writeLocked(0)
}

// Disable stops steering and returns the stage to centre, so disabling the
// feature leaves ordinary stereo rather than a stage frozen off to one side.
func (s *Steerer) Disable() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.enabled {
		return nil
	}
	s.enabled = false
	if s.failed != nil {
		return nil
	}
	s.panner.Reset()
	s.current = 0
	return s.writeLocked(0)
}

// Enabled reports whether poses are being followed.
func (s *Steerer) Enabled() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.enabled && s.failed == nil
}

// Err reports why steering stopped, or nil.
func (s *Steerer) Err() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.failed
}

// Update follows a head pose. yaw is degrees of leftward head rotation as
// reported by the fusion filter; the stage moves opposite to the head so it
// appears fixed in the room.
//
// Returns the angle actually written. Poses arriving while disabled are
// dropped rather than queued: they describe where the head was, and by the
// time steering resumes that is stale.
func (s *Steerer) Update(yaw float64) (float64, error) {
	return s.step(yaw, maxStep)
}

func (s *Steerer) step(yaw, maxStep float64) (float64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if !s.enabled || s.failed != nil {
		return s.current, s.failed
	}
	if math.IsNaN(yaw) || math.IsInf(yaw, 0) {
		// A broken sample must not poison the stage angle.
		return s.current, nil
	}

	target := wrap180(float64(s.sign) * yaw)
	if !s.have {
		s.current, s.have = target, true
	} else {
		// Move at most maxStep toward the target, by the short way round.
		delta := wrap180(target - s.current)
		if delta > maxStep {
			delta = maxStep
		} else if delta < -maxStep {
			delta = -maxStep
		}
		s.current = wrap180(s.current + delta)
	}

	if err := s.writeLocked(s.current); err != nil {
		return s.current, err
	}
	return s.current, nil
}

// Recentre moves the stage back to straight ahead without waiting for the
// pose to drift back, for when the wearer re-references their forward
// direction.
func (s *Steerer) Recentre() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.enabled || s.failed != nil {
		return s.failed
	}
	s.current = 0
	return s.writeLocked(0)
}

// Stop disables steering and closes the connection.
func (s *Steerer) Stop() error {
	s.mu.Lock()
	enabled := s.enabled
	s.enabled = false
	s.mu.Unlock()

	if enabled {
		s.mu.Lock()
		if s.failed == nil {
			s.panner.Reset()
			_ = s.writeLocked(0) // best effort: we are shutting down anyway
		}
		s.mu.Unlock()
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	return s.conn.Close()
}

// writeLocked pushes the gains for one stage angle. Caller holds mu.
func (s *Steerer) writeLocked(angle float64) error {
	gains := s.panner.Changed(angle, steerEpsilon)
	if len(gains) == 0 {
		return nil
	}
	if err := s.conn.Write(gains); err != nil {
		// The graph is gone or the transport broke. Stop rather than retry
		// every 40ms: something outside our control has to change first, and
		// the daemon surfaces Err() as a diagnostic.
		s.failed = fmt.Errorf("spatial steering stopped: %w", err)
		s.enabled = false
		return s.failed
	}
	return nil
}

// Idle is how long a pose stream may be silent before the stage is eased
// back to centre. Without this a dropped connection freezes the stage
// wherever it happened to be, which sounds broken.
const Idle = 160 * time.Millisecond

// Mix interpolates the direct and binaural paths in short control steps.
// LFE bypasses spatialization and must not be doubled during the blend.
func (s *Steerer) Mix(percent int, layout string) error {
	if percent < 0 || percent > 100 {
		return errors.New("invalid mix")
	}
	for {
		s.mu.Lock()
		if !s.enabled || s.failed != nil {
			err := s.failed
			s.mu.Unlock()
			return err
		}
		next := s.mix + min(5, max(-5, percent-s.mix))
		wet := float64(next) / 100
		headroom := map[string]float64{"stereo": 1, "5.1": 0.5, "7.1": 0.4}[layout]
		var gains []Gain
		for _, ear := range []string{"L", "R"} {
			gains = append(gains, Gain{"blend" + ear + ":Gain 1", wet * headroom}, Gain{"blend" + ear + ":Gain 2", (1 - wet) * headroom})
			if layout != "stereo" {
				gains = append(gains, Gain{"blend" + ear + ":Gain 3", wet * 0.7071 * headroom})
			}
		}
		err := s.conn.Write(gains)
		if err != nil {
			s.failed = err
			s.enabled = false
		} else {
			s.mix = next
		}
		s.mu.Unlock()
		if err != nil || next == percent {
			return err
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// applyOutput changes both ears in one batch, stepping by at most 1 dB.
// It is invoked by the serialized control path, outside the audio callback.
func (s *Steerer) applyOutput(opts Options) error {
	if err := s.Mix(opts.Intensity, opts.Layout); err != nil {
		return err
	}
	for {
		s.mu.Lock()
		if s.failed != nil || s.eq == opts.EQ {
			err := s.failed
			s.mu.Unlock()
			return err
		}
		var gains []Gain
		for i, goal := range opts.EQ {
			if goal == s.eq[i] {
				continue
			}
			s.eq[i] += max(-1, min(1, goal-s.eq[i]))
			for _, ear := range []string{"L", "R"} {
				gains = append(gains, Gain{Control: fmt.Sprintf("eq%s%d:Gain", ear, i), Value: float64(s.eq[i])})
			}
		}
		err := s.conn.Write(gains)
		if err != nil {
			s.failed = err
			s.enabled = false
		}
		done := s.eq == opts.EQ
		s.mu.Unlock()
		if done || err != nil {
			return err
		}
		time.Sleep(8 * time.Millisecond)
	}
}
