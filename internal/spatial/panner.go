// Package spatial steers the binaural filter graph from a head pose.
//
// The graph (see scripts/build-graph.py) holds one measured impulse response
// pair per direction of a fixed bank, because a loaded PipeWire graph's
// filters cannot change. Rotating the sound stage is therefore done purely
// with mixer gains: for each virtual loudspeaker this package works out
// which two bank directions bracket its head-relative angle and how much
// signal each should receive.
//
// Only changed gains cross into the audio graph during playback.
package spatial

import (
	"fmt"
	"math"
	"sort"
)

// Speaker is a virtual loudspeaker: where a channel of the source material
// sits in the room, in degrees from straight ahead, positive to the left.
type Speaker struct {
	// Slot is the mixer input the channel arrives on, 1-based, matching the
	// graph's "Gain <slot>" control names.
	Slot int

	// Azimuth is the speaker's position in the room. It does not move; the
	// listener's head does.
	Azimuth float64
}

// StereoSpeakers is the standard stereo triangle: wide enough to give an
// image, narrow enough to stay plausible. Slots match the graph's mixer
// inputs, where input 1 carries the left channel.
var StereoSpeakers = []Speaker{
	{Slot: 1, Azimuth: 30},
	{Slot: 2, Azimuth: -30},
}

// Gain is one control value to write into the graph.
type Gain struct {
	// Control is the graph-qualified control name, e.g. "m090:Gain 1".
	Control string
	Value   float64
}

// Panner converts head yaw into graph gains.
type Panner struct {
	step        float64
	controls    []control
	initialized bool
}

type control struct {
	name  string
	delta float64
	last  float64
}

// NewPanner returns a panner for a bank of directions.
//
// azimuths are the bank's directions in degrees; they must be uniformly
// spaced, since the crossfade assumes a constant step. speakers are the
// virtual loudspeaker positions.
func NewPanner(azimuths []int, speakers []Speaker) (*Panner, error) {
	if len(azimuths) < 4 {
		return nil, fmt.Errorf("need at least 4 bank directions, got %d", len(azimuths))
	}
	if len(speakers) == 0 {
		return nil, fmt.Errorf("no speakers")
	}

	sorted := make([]int, len(azimuths))
	copy(sorted, azimuths)
	sort.Ints(sorted)

	step := 360.0 / float64(len(sorted))
	for i, az := range sorted {
		want := float64(i) * step
		if math.Abs(float64(az)-want) > 0.5 {
			return nil, fmt.Errorf(
				"bank must be uniformly spaced: direction %d is at %d degrees, "+
					"expected %.0f for a %d-direction bank", i, az, want, len(sorted))
		}
	}

	p := &Panner{step: step, controls: make([]control, 0, len(sorted)*len(speakers))}
	for _, az := range sorted {
		for _, sp := range speakers {
			p.controls = append(p.controls, control{name: fmt.Sprintf("m%03d:Gain %d", az, sp.Slot), delta: float64(az) - sp.Azimuth})
		}
	}
	return p, nil
}

// Gains returns every control value for a head turned yaw degrees to the
// left. Controls that should be silent are included with value 0 so the
// caller never has to remember what was set last.
func (p *Panner) Gains(yaw float64) []Gain {
	out := make([]Gain, len(p.controls))
	for i, c := range p.controls {
		out[i] = Gain{Control: c.name, Value: p.weight(c.delta, -yaw)}
	}
	return out
}

// Changed returns only the gains that differ from the previous call by more
// than eps, and records them as the new baseline.
//
// At rest almost nothing changes, and even during a turn only the few
// directions near each speaker are active, so this keeps a 25 Hz update to a
// handful of values instead of rewriting the whole bank.
func (p *Panner) Changed(yaw, eps float64) []Gain {
	var out []Gain
	for i := range p.controls {
		c := &p.controls[i]
		v := p.weight(c.delta, -yaw)
		if p.initialized && math.Abs(c.last-v) <= eps {
			continue
		}
		if out == nil {
			capacity := len(p.controls)
			if p.initialized {
				capacity = min(8, capacity)
			}
			out = make([]Gain, 0, capacity)
		}
		c.last = v
		out = append(out, Gain{Control: c.name, Value: v})
	}
	p.initialized = true
	return out
}

// Reset forgets the previous gains, so the next Changed call reports
// everything. Use after reloading the graph, whose controls are back at
// their configured defaults.
func (p *Panner) Reset() {
	p.initialized = false
}

// weight is how much a speaker at `target` contributes to bank direction
// `az`.
//
// Linear rather than constant-power (square-root) panning: the two
// bracketing responses are measurements of nearly the same direction and so
// are highly correlated, and summing them linearly approximates the impulse
// response between them. Constant-power panning would preserve energy for
// uncorrelated signals but here it overshoots, making directions between
// bank points louder than the measured ones.
func (p *Panner) weight(az, target float64) float64 {
	delta := math.Abs(wrap180(target - az))
	if delta >= p.step {
		return 0
	}
	return 1 - delta/p.step
}

func wrap180(deg float64) float64 {
	deg = math.Mod(deg, 360)
	if deg > 180 {
		deg -= 360
	}
	if deg < -180 {
		deg += 360
	}
	return deg
}
