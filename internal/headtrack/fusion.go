// Package headtrack turns raw AirPods sensor samples into head orientation.
//
// The accessory streams six raw counts (see internal/airpods/aap): three
// from an accelerometer and three that carry rate rather than absolute
// orientation. That split, and which axes are which, was established
// against hardware — see docs/PROTOCOL.md.
//
// Two consequences shape this package:
//
//   - Tilt is absolute. Gravity gives an unambiguous reference, so pitch
//     and roll never drift.
//   - Heading is not. Rotating about the gravity vector cannot move an
//     accelerometer, so yaw must be integrated from the rate axes. That
//     drifts, and the only cure without a magnetometer is to re-centre
//     while the head is still — which is what Apple's own spatial audio
//     does when it slowly pulls the stage back to centre.
//
// The sensor is mounted at an angle inside the ear, so "level" is not
// aligned with any axis: at rest gravity reads roughly (-862, 470, 343).
// Orientation is therefore measured relative to a captured reference
// posture rather than an assumed axis convention.
package headtrack

import (
	"errors"
	"math"
)

// The SIGN of the turn-rate field is not stable across sessions: the
// accessory streams sensor data primary-bud-first, and the two buds are
// mirror images, so the polarity inverts when the primary bud swaps.
// Callers must establish the sign for the current session (see
// docs/PROTOCOL.md) rather than assuming it. Consuming heading with an
// inverted sign is worse than having no heading at all.
//
// DefaultYawScale converts turn-rate counts (aap.HeadSample.YawRate) into
// degrees per second. Measured on AirPods Pro 3 from repeated 90° turns:
// three independent runs gave 0.2096, 0.1739 and 0.1932, the best of them
// consistent to ±5% with left and right turns of opposite sign. Treat it as
// a good estimate, not a specification — re-measure per device with
// scripts/head-calibrate.py --scale.
const DefaultYawScale = 0.193

// GravityCounts is one g in raw accelerometer counts. Measured: the vector
// magnitude held at ~1040 across every pose in the calibration, which is
// itself the check that these axes really are an accelerometer.
const GravityCounts = 1040.0

const (
	// stillRate is the rate magnitude (counts) below which the head counts
	// as stationary. Rate axes read ~0 at rest, so this is comfortably
	// above their noise floor.
	stillRate = 40.0

	// stillHold is how long the head must be stationary before yaw starts
	// being pulled back to centre.
	stillHold = 1.5

	// recenterPerSecond is the fraction of accumulated yaw removed each
	// second while stationary. Slow enough to be unnoticeable, fast enough
	// that drift cannot accumulate indefinitely.
	recenterPerSecond = 0.35

	// biasBlend is how strongly a stationary sample updates the estimated
	// rate bias. Small, so a slow drift is tracked without a brief pause
	// mid-turn corrupting it.
	biasBlend = 0.02

	// MaxGap bounds integration across missing samples at the measured 25 Hz.
	MaxGap = 0.16
)

// Orientation is a head pose in degrees.
type Orientation struct {
	// Pitch and Roll are absolute tilts relative to the reference posture,
	// derived from gravity. They do not drift.
	Pitch float64
	Roll  float64

	// Yaw is heading relative to the reference posture, integrated from the
	// rate axes. It drifts and is pulled back to centre while the head is
	// still; treat it as relative, never as a compass bearing.
	Yaw float64

	// Still reports whether the head is currently stationary.
	Still bool

	// Calibrated is true only after two opposite turns in this session.
	Calibrated bool
}

// Fusion converts a stream of samples into orientation. It is not safe for
// concurrent use; feed it from one goroutine.
type Fusion struct {
	// yawAxis selects which rate axis drives heading, and yawScale converts
	// its counts into degrees per second.
	yawAxis  int
	yawScale float64

	ref      [3]float64 // reference gravity, unit length
	east     [3]float64 // reference-frame axes spanning the tilt plane
	north    [3]float64
	haveRef  bool
	yaw      float64
	bias     float64
	stillFor float64
	gravity  [3]float64

	// The polarity of the sensor frame is unknown until the wearer
	// demonstrates a left turn and its inverse. Never persist this sign.
	polarity    float64
	calibrating bool
	guided      bool
	leftTurn    float64
	excursion   float64
	elapsed     float64
}

// New returns a fusion filter.
//
// yawAxis is the index (0–2) of the rate axis that responds to turning;
// yawScale converts that axis's counts to degrees per second. Neither can
// be derived from first principles — both come from calibration, and the
// defaults are deliberately conservative starting points rather than
// measured truth.
func New(yawAxis int, yawScale float64) *Fusion {
	if yawAxis < 0 || yawAxis > 2 {
		yawAxis = 1
	}
	if !(yawScale > 0) || math.IsInf(yawScale, 0) {
		yawScale = DefaultYawScale
	}
	return &Fusion{yawAxis: yawAxis, yawScale: yawScale}
}

// Recenter makes the next sample the reference posture: the pose the wearer
// is in becomes zero pitch, roll and yaw.
func (f *Fusion) Recenter() {
	f.haveRef = false
	f.yaw = 0
	f.stillFor = 0
	f.gravity = [3]float64{}
}

// Calibrate records a leftward turn followed by a return to centre.
// Integration here is separate from yaw because the wearer may hold a pose
// long enough for the drift compensator to pull the displayed yaw to zero.
func (f *Fusion) Calibrate(action string) error {
	switch action {
	case "start", "guided":
		if !f.haveRef {
			return errors.New("no valid gravity reference")
		}
		f.polarity, f.leftTurn, f.excursion, f.elapsed = 0, 0, 0, 0
		f.calibrating = true
		f.guided = action == "guided"
		f.Recenter()
	case "left":
		if !f.calibrating || f.leftTurn != 0 || math.Abs(f.excursion) < 15 || math.Abs(f.excursion) > 135 {
			return errors.New("face forward, start calibration and turn left 30–90 degrees")
		}
		f.leftTurn, f.excursion = f.excursion, 0
	case "center":
		if !f.calibrating && f.polarity == 0 {
			return errors.New("start calibration first")
		}
		if f.calibrating {
			if f.leftTurn == 0 || f.leftTurn*f.excursion >= 0 || math.Abs(f.leftTurn+f.excursion) > math.Abs(f.leftTurn)*0.5 {
				return errors.New("return to the original position before centering")
			}
			f.finishCalibration()
			return nil
		}
		f.Recenter()
	default:
		return errors.New("expected guided, start, left or center")
	}
	return nil
}

// Calibration is the next instruction for an explicit, hands-free round trip.
// Only the wearer can tell us that the first turn will be to the left.
func (f *Fusion) Calibration() string {
	switch {
	case !f.haveRef:
		return "waiting"
	case f.calibrating && f.leftTurn == 0:
		return "turn"
	case f.calibrating:
		return "return"
	case f.polarity != 0:
		return "calibrated"
	default:
		return "ready"
	}
}

func (f *Fusion) advanceGuide() {
	if !f.calibrating || !f.guided || !f.haveRef || f.stillFor < .16 {
		return
	}
	if f.leftTurn == 0 {
		if turn := math.Abs(f.excursion); turn >= 22 && turn <= 115 {
			f.leftTurn, f.excursion = f.excursion, 0
		}
		return
	}
	// Require an actual inverse turn and a short hold near the starting point.
	if math.Abs(f.leftTurn+f.excursion) <= math.Min(12, math.Abs(f.leftTurn)*.3) {
		f.finishCalibration()
	}
}

func (f *Fusion) finishCalibration() {
	f.polarity = math.Copysign(1, f.leftTurn)
	f.calibrating = false
	f.yaw, f.stillFor = 0, 0
	f.setReference(f.gravity)
}

// Update folds in one sample, taking the turn rate from the configured
// axis. Prefer UpdateRate: the field that actually carries turn rate on the
// hardware measured here is not one of the six decoded axes but a separate
// frame field (see aap.HeadSample.YawRate).
func (f *Fusion) Update(axes [6]int16, dt float64) Orientation {
	return f.UpdateRate(axes, axes[f.yawAxis], dt)
}

// UpdateRate folds in one sample with the turn rate supplied explicitly.
// dt is the interval since the previous sample in seconds; samples arrive
// at about 25 Hz.
func (f *Fusion) UpdateRate(axes [6]int16, yawRate int16, dt float64) Orientation {
	if !(dt > 0 && dt <= MaxGap) || math.Abs(float64(yawRate)*f.yawScale) > 1080 {
		// A reconnect, a new primary, or corrupt packet may change the sign.
		*f = *New(f.yawAxis, f.yawScale)
		return Orientation{}
	}
	if f.calibrating {
		f.elapsed += dt
		if f.elapsed > 30 {
			f.calibrating = false
		}
	}
	acc := [3]float64{
		float64(axes[3]), float64(axes[4]), float64(axes[5]),
	}
	// Using acceleration directly during an impact gives an arbitrary tilt.
	if norm := math.Sqrt(dot(acc, acc)); math.Abs(norm-GravityCounts) < 0.25*GravityCounts {
		g := normalize(acc)
		if !f.haveRef {
			f.setReference(g)
			f.gravity = g
		} else {
			blend := 1 - math.Exp(-dt/0.04)
			for i := range g {
				f.gravity[i] += (g[i] - f.gravity[i]) * blend
			}
			f.gravity = normalize(f.gravity)
		}
	}

	rate := float64(yawRate) - f.bias
	// Stillness is judged from the turn rate itself: the decoded axes carry
	// no rotation signal, so they cannot report whether the head is moving.
	still := math.Abs(rate) < stillRate

	if still {
		f.stillFor += dt
		// Track the rate axis's zero point while stationary; without this
		// a small constant offset integrates into steady false rotation.
		f.bias += (float64(yawRate) - f.bias) * (1 - math.Pow(1-biasBlend, dt/0.04))
	} else {
		f.stillFor = 0
		step := rate * f.yawScale * dt
		if f.calibrating {
			f.excursion += step
		}
		f.yaw += step
	}

	if still && f.stillFor > stillHold {
		// Drift has no external reference to correct against, so decay
		// toward centre rather than let it accumulate.
		f.yaw *= math.Exp(-recenterPerSecond * dt)
	}
	f.yaw = wrap180(f.yaw)

	f.advanceGuide()
	pitch, roll := f.tilt(f.gravity)
	yaw := f.yaw
	if f.polarity != 0 {
		yaw *= f.polarity
	}
	return Orientation{Pitch: pitch, Roll: roll, Yaw: yaw, Still: still, Calibrated: f.haveRef && f.polarity != 0}
}

// setReference captures the current gravity direction as "level" and builds
// two perpendicular axes spanning the plane of tilt around it.
func (f *Fusion) setReference(g [3]float64) {
	f.ref = g
	// Axis 5 responds to roll. Project it onto the tangent plane,
	// leaving axes 3 and 4 to capture pitch (see docs/PROTOCOL.md).
	seed := [3]float64{0, 0, 1}
	if math.Abs(dot(seed, g)) > 0.9 {
		seed = [3]float64{1, 0, 0}
	}
	f.east = normalize(cross(g, seed))
	f.north = normalize(cross(g, f.east))
	f.haveRef = true
}

// tilt resolves the current gravity direction into two absolute angles
// relative to the reference posture.
func (f *Fusion) tilt(g [3]float64) (pitch, roll float64) {
	if !f.haveRef {
		return 0, 0
	}
	return degrees(math.Asin(clamp(dot(g, f.east), -1, 1))),
		degrees(math.Asin(clamp(dot(g, f.north), -1, 1)))
}

func normalize(v [3]float64) [3]float64 {
	n := math.Sqrt(v[0]*v[0] + v[1]*v[1] + v[2]*v[2])
	if n == 0 {
		return [3]float64{}
	}
	return [3]float64{v[0] / n, v[1] / n, v[2] / n}
}

func dot(a, b [3]float64) float64 {
	return a[0]*b[0] + a[1]*b[1] + a[2]*b[2]
}

func cross(a, b [3]float64) [3]float64 {
	return [3]float64{
		a[1]*b[2] - a[2]*b[1],
		a[2]*b[0] - a[0]*b[2],
		a[0]*b[1] - a[1]*b[0],
	}
}

func clamp(v, lo, hi float64) float64 { return math.Min(math.Max(v, lo), hi) }

func degrees(rad float64) float64 { return rad * 180 / math.Pi }

func wrap180(deg float64) float64 {
	for deg > 180 {
		deg -= 360
	}
	for deg < -180 {
		deg += 360
	}
	return deg
}
