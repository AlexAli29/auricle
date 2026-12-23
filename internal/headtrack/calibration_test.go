package headtrack_test

import (
	"math"
	"testing"

	"github.com/AlexAli29/auricle/internal/headtrack"
)

func TestPolarityRequiresRoundTripAndExpires(t *testing.T) {
	for _, polarity := range []int16{-1, 1} {
		f := headtrack.New(1, 0)
		turn := func(rate int16) headtrack.Orientation {
			return feed(f, sample(restingGravity, [3]int16{0, polarity * rate, 0}), 1)
		}
		if turn(0).Calibrated {
			t.Fatal("unproven sign")
		}
		if err := f.Calibrate("start"); err != nil {
			t.Fatal(err)
		}
		if err := f.Calibrate("left"); err == nil {
			t.Fatal("accepted stationary turn")
		}
		turn(240)
		turn(0)
		if err := f.Calibrate("left"); err != nil {
			t.Fatal(err)
		}
		if err := f.Calibrate("center"); err == nil {
			t.Fatal("no inverse turn")
		}
		turn(-245)
		if err := f.Calibrate("center"); err != nil {
			t.Fatal(err)
		}
		pose := turn(235)
		if !pose.Calibrated || math.Abs(pose.Yaw-45) > 2 {
			t.Fatalf("polarity=%d: %+v", polarity, pose)
		}
		if err := f.Calibrate("center"); err != nil {
			t.Fatal(err)
		}
		if pos := turn(0); !pos.Calibrated || pos.Yaw != 0 {
			t.Fatalf("manual center: %+v", pos)
		}
		f.Update([6]int16{}, 0.3)
		if turn(0).Calibrated {
			t.Fatal("stale link retained its polarity")
		}
	}
}

func TestPitchRollAndOutlier(t *testing.T) {
	f := headtrack.New(1, 0)
	rest := sample([3]int16{0, 1040, 0}, [3]int16{})
	f.Update(rest, 0.04)
	pitch := feed(f, sample([3]int16{520, 901, 0}, [3]int16{}), 1)
	if math.Abs(pitch.Pitch-30) > 0.1 || math.Abs(pitch.Roll) > 0.1 {
		t.Fatalf("pitch %+v", pitch)
	}
	roll := feed(f, sample([3]int16{0, 901, -520}, [3]int16{}), 1)
	if math.Abs(roll.Roll-30) > 0.1 || math.Abs(roll.Pitch) > 0.1 {
		t.Fatalf("roll %+v", roll)
	}
	if next := f.Update(sample([3]int16{12000, 100, 1300}, [3]int16{}), 0.04); next.Roll != roll.Roll {
		t.Fatalf("accepted acceleration: %+v", next)
	}
	for _, dt := range []float64{0, -1, math.NaN(), math.Inf(1), 0.2} {
		if pose := f.UpdateRate(rest, 400, dt); pose.Yaw != 0 {
			t.Fatalf("integrated invalid dt=%v: %+v", dt, pose)
		}
	}
}

func BenchmarkFusion(b *testing.B) {
	f := headtrack.New(1, 0)
	b.ReportAllocs()
	for b.Loop() {
		f.UpdateRate(sample(restingGravity, [3]int16{}), 100, 0.04)
	}
}

func TestTwoHourTrackingReplay(t *testing.T) {
	// Replay two hours at 25 Hz without wall-clock waits. Alternate measured
	// signs between sessions and omit a packet every 10 seconds. The pose
	// should settle without accumulating a bias during each quiet period.
	rest := sample(restingGravity, [3]int16{})
	f := headtrack.New(1, 0)
	for minute := range 120 {
		polarity := int16(1 - 2*(minute%2))
		f.UpdateRate(rest, 0, 0.04)
		if err := f.Calibrate("start"); err != nil {
			t.Fatal(err)
		}
		for sigma := range 2 {
			for range 25 {
				f.UpdateRate(rest, polarity*int16(1-2*sigma)*235, 0.04)
			}
			if err := f.Calibrate([]string{"left", "center"}[sigma]); err != nil {
				t.Fatal(err)
			}
		}
		for range 5 {
			for i := range 249 {
				dt := 0.04
				if i == 100 {
					dt = 0.08
				}
				rate := int16(i%7 - 3)
				if i < 25 {
					rate += polarity * 235
				}
				pose := f.UpdateRate(rest, rate, dt)
				if !pose.Calibrated || math.IsNaN(pose.Yaw) || math.Abs(pose.Yaw) > 60 || (i == 24 && pose.Yaw < 40) || (i == 248 && math.Abs(pose.Yaw) > 5) {
					t.Fatalf("minute=%d sample=%d pose=%+v", minute, i, pose)
				}
			}
		}
		for range 200 {
			f.UpdateRate(rest, 0, 0.04)
		}
		if f.UpdateRate(rest, 0, 2).Calibrated {
			t.Fatal("stale session")
		}
	}
}

func TestGuidedCalibration(t *testing.T) {
	for _, sign := range []int16{-1, 1} {
		f := headtrack.New(1, 0)
		rest := sample(restingGravity, [3]int16{})
		run := func(n int, rate int16) headtrack.Orientation {
			var pose headtrack.Orientation
			for range n {
				pose = f.UpdateRate(rest, sign*rate, .04)
			}
			return pose
		}
		if f.Calibration() != "waiting" || f.Calibrate("guided") == nil {
			t.Fatal("no gravity reference yet")
		}
		run(4, 0)
		if f.Calibration() != "ready" || f.Calibrate("guided") != nil {
			t.Fatal("expected guided calibration")
		}
		run(10, 20)
		run(5, 250)
		run(7, 0)
		if f.Calibration() != "turn" {
			t.Fatal("accepted a small movement")
		}
		run(18, 250)
		run(7, 0)
		if f.Calibration() != "return" {
			t.Fatal("left hold was not recognized")
		}
		run(12, -250)
		if run(8, 0).Calibrated {
			t.Fatal("accepted partial return")
		}
		run(11, -250)
		if !run(8, 0).Calibrated || f.Calibration() != "calibrated" {
			t.Fatal("did not complete")
		}
		if y := run(25, 235).Yaw; math.Abs(y-45) > 2 {
			t.Fatalf("wrong sign or scale: %v", y)
		}
		if f.Calibrate("guided") != nil || run(765, 0).Calibrated || f.Calibration() != "ready" {
			t.Fatal("unfinished guide must expire")
		}
		if f.Calibrate("guided") != nil {
			t.Fatal("cannot restart")
		}
		run(22, 250)
		run(5, 0)
		f.UpdateRate(rest, 0, .21)
		run(22, -250)
		if run(5, 0).Calibrated || f.Calibration() != "ready" {
			t.Fatal("accepted a turn from a previous session")
		}
	}
}
