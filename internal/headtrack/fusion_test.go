package headtrack_test

import (
	"math"
	"testing"

	"github.com/AlexAli29/auricle/internal/headtrack"
)

// restingGravity is the accelerometer reading measured with the head
// upright and facing forward. Its magnitude is ~1 g, which is what
// identified these axes as an accelerometer in the first place.
var restingGravity = [3]int16{-862, 470, 343}

func sample(g [3]int16, rate [3]int16) [6]int16 {
	return [6]int16{rate[0], rate[1], rate[2], g[0], g[1], g[2]}
}

func feed(f *headtrack.Fusion, s [6]int16, seconds float64) headtrack.Orientation {
	var out headtrack.Orientation
	for t := 0.0; t < seconds; t += 0.04 {
		out = f.Update(s, 0.04)
	}
	return out
}

func TestRestingPoseIsLevel(t *testing.T) {
	f := headtrack.New(1, 0.5)
	got := feed(f, sample(restingGravity, [3]int16{0, 0, 0}), 0.5)
	if math.Abs(got.Pitch) > 0.5 || math.Abs(got.Roll) > 0.5 {
		t.Errorf("resting pose should read level, got pitch=%.2f roll=%.2f",
			got.Pitch, got.Roll)
	}
	if !got.Still {
		t.Error("zero rate should read as still")
	}
}

func TestTiltIsAbsoluteAndDoesNotDrift(t *testing.T) {
	f := headtrack.New(1, 0.5)
	feed(f, sample(restingGravity, [3]int16{0, 0, 0}), 0.5)

	// Rotate gravity within the sensor's plane: a real tilt.
	tilted := [3]int16{-862, 343, -470}
	first := feed(f, sample(tilted, [3]int16{0, 0, 0}), 0.5)
	later := feed(f, sample(tilted, [3]int16{0, 0, 0}), 10)

	if math.Abs(first.Pitch-later.Pitch) > 0.01 ||
		math.Abs(first.Roll-later.Roll) > 0.01 {
		t.Errorf("tilt drifted: %.2f/%.2f -> %.2f/%.2f",
			first.Pitch, first.Roll, later.Pitch, later.Roll)
	}
	if math.Abs(first.Pitch) < 1 && math.Abs(first.Roll) < 1 {
		t.Error("a tilted gravity vector must produce a non-zero angle")
	}
}

func TestYawIntegratesWhileTurning(t *testing.T) {
	f := headtrack.New(1, 1.0) // 1 count == 1 deg/s
	feed(f, sample(restingGravity, [3]int16{0, 0, 0}), 0.5)

	// Two seconds of a steady 45 counts/s turn ≈ 90 degrees.
	got := feed(f, sample(restingGravity, [3]int16{0, 45, 0}), 2)
	if got.Yaw < 60 || got.Yaw > 110 {
		t.Errorf("yaw = %.1f, want roughly 90", got.Yaw)
	}
	if got.Still {
		t.Error("a turning head must not read as still")
	}
}

func TestYawRecentersWhenStill(t *testing.T) {
	f := headtrack.New(1, 1.0)
	feed(f, sample(restingGravity, [3]int16{0, 0, 0}), 0.5)
	turned := feed(f, sample(restingGravity, [3]int16{0, 45, 0}), 2)
	if turned.Yaw < 10 {
		t.Fatalf("setup failed: yaw = %.1f", turned.Yaw)
	}
	// Holding still must pull the accumulated heading back toward centre,
	// because nothing else can correct integration drift.
	settled := feed(f, sample(restingGravity, [3]int16{0, 0, 0}), 20)
	if math.Abs(settled.Yaw) > math.Abs(turned.Yaw)/4 {
		t.Errorf("yaw did not re-centre: %.1f -> %.1f", turned.Yaw, settled.Yaw)
	}
}

func TestRateBiasDoesNotBecomeRotation(t *testing.T) {
	f := headtrack.New(1, 1.0)
	// A constant small offset on the rate axis, head never moving: without
	// bias tracking this integrates into a large phantom rotation.
	got := feed(f, sample(restingGravity, [3]int16{0, 12, 0}), 30)
	if math.Abs(got.Yaw) > 15 {
		t.Errorf("constant rate bias produced %.1f degrees of phantom yaw", got.Yaw)
	}
}

func TestRecenterZeroesThePose(t *testing.T) {
	f := headtrack.New(1, 1.0)
	feed(f, sample(restingGravity, [3]int16{0, 0, 0}), 0.5)
	feed(f, sample([3]int16{-862, 343, -470}, [3]int16{0, 30, 0}), 1)

	f.Recenter()
	got := feed(f, sample([3]int16{-862, 343, -470}, [3]int16{0, 0, 0}), 0.5)
	if math.Abs(got.Pitch) > 0.5 || math.Abs(got.Roll) > 0.5 ||
		math.Abs(got.Yaw) > 0.5 {
		t.Errorf("after recentre expected zeros, got %.2f/%.2f/%.2f",
			got.Pitch, got.Roll, got.Yaw)
	}
}

func TestMissingSamplesDoNotExplodeYaw(t *testing.T) {
	f := headtrack.New(1, 1.0)
	feed(f, sample(restingGravity, [3]int16{0, 0, 0}), 0.5)
	// A stalled stream reporting a huge dt must not integrate a huge jump.
	got := f.Update(sample(restingGravity, [3]int16{0, 45, 0}), 3600)
	if math.Abs(got.Yaw) > 10 {
		t.Errorf("implausible dt produced %.1f degrees", got.Yaw)
	}
}

func TestMeasuredScaleTurnsCountsIntoDegrees(t *testing.T) {
	// A 90 degree turn was measured as ~470 count-seconds on the turn-rate
	// field, so integrating that much at the default scale must come back
	// out near 90 degrees.
	f := headtrack.New(1, headtrack.DefaultYawScale)
	f.UpdateRate(sample(restingGravity, [3]int16{0, 0, 0}), 0, 0.04)

	// 470 count-seconds delivered as 235 counts for 2 seconds.
	var got headtrack.Orientation
	for t := 0.0; t < 2; t += 0.04 {
		got = f.UpdateRate(sample(restingGravity, [3]int16{0, 0, 0}), 235, 0.04)
	}
	if got.Yaw < 75 || got.Yaw > 105 {
		t.Errorf("yaw = %.1f, want roughly 90 for a measured 90 degree turn",
			got.Yaw)
	}
}

func TestDefaultScaleUsedWhenUnset(t *testing.T) {
	a := headtrack.New(1, 0)
	b := headtrack.New(1, headtrack.DefaultYawScale)
	for i := 0; i < 20; i++ {
		a.UpdateRate(sample(restingGravity, [3]int16{0, 0, 0}), 200, 0.04)
		b.UpdateRate(sample(restingGravity, [3]int16{0, 0, 0}), 200, 0.04)
	}
	if got, want := a.UpdateRate(sample(restingGravity, [3]int16{0, 0, 0}), 200, 0.04).Yaw,
		b.UpdateRate(sample(restingGravity, [3]int16{0, 0, 0}), 200, 0.04).Yaw; got != want {
		t.Errorf("unset scale gave %.2f, default gave %.2f", got, want)
	}
}
