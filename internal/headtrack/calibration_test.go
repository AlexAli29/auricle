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
