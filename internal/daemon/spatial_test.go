package daemon

import (
	"testing"
	"time"

	"github.com/AlexAli29/auricle/internal/headtrack"
	"github.com/AlexAli29/auricle/internal/spatial"
)

func TestSpatialPatch(t *testing.T) {
	defaults := spatial.NewController(nil).Status().Options
	fixed, err := parseSpatial([]byte(`{"enabled":true}`), defaults)
	if err != nil || fixed.Mode != "fixed" || fixed.Intensity != 100 {
		t.Fatalf("GTK enable: %+v %v", fixed, err)
	}
	tracked, err := parseSpatial([]byte(`{"mode":"tracked","address":"aa","layout":"7.1","intensity":0}`), fixed)
	if err != nil || tracked.Address != "AA" || tracked.Intensity != 0 || tracked.Mode != "tracked" || tracked.Layout != "7.1" {
		t.Fatalf("GPUI: %+v %v", tracked, err)
	}
	off, err := parseSpatial([]byte(`{"enabled":false}`), tracked)
	if err != nil || off.Intensity != 0 || off.Mode != "off" {
		t.Fatalf("GTK disable: %+v %v", off, err)
	}
	for _, invalid := range []string{`{}`, `null`, `{"mode":"tracked"}`, `{"intensity":-1}`, `{"intensity":101}`, `{"layout":"mono"}`, `{"mode":"fixed","enabled":false}`} {
		if _, err := parseSpatial([]byte(invalid), defaults); err == nil {
			t.Errorf("invalid spatial patch accepted: %s", invalid)
		}
	}
}

func TestEqualizerPatch(t *testing.T) {
	before := spatial.Options{Mode: "fixed", Layout: "7.1", Intensity: 68, HRTF: "default"}
	after, err := parseSpatial([]byte(`{"eq":[-6,0,6],"address":"AB"}`), before)
	if err != nil || after.EQ != [3]int{-6, 0, 6} || after.Intensity != 68 || after.Mode != "fixed" {
		t.Fatalf("EQ patch %+v: %v", after, err)
	}
	next, err := parseSpatial([]byte(`{"intensity":0}`), after)
	if err != nil || next.EQ != after.EQ {
		t.Fatal("partial patch discarded EQ")
	}
	for _, bad := range []string{"null", "[]", "[0,1]", "[1,2,3,4]", "[-7,0,0]", "[0,7,0]", "[null,0,1]", "[0,1.2,2]", "true"} {
		if _, err := parseSpatial([]byte(`{"eq":`+bad+`}`), before); err == nil {
			t.Errorf("accepted EQ %s", bad)
		}
	}
}

func TestRouteNeedsExplicitSelection(t *testing.T) {
	defaults := spatial.NewController(nil).Status().Options
	opts, err := parseSpatial([]byte(`{"mode":"fixed","address":"aa"}`), defaults)
	if err != nil || opts.AutoRoute {
		t.Fatalf("legacy control moved output: %+v, %v", opts, err)
	}
	opts, err = parseSpatial([]byte(`{"mode":"tracked","address":"aa","auto_route":true}`), opts)
	if err != nil || !opts.AutoRoute {
		t.Fatalf("missing route: %+v, %v", opts, err)
	}
	for _, patch := range []string{`{"layout":"5.1"}`, `{"intensity":10}`, `{"mode":"fixed"}`} {
		if o, e := parseSpatial([]byte(patch), opts); e != nil || !o.AutoRoute {
			t.Errorf("lost route: %+v, %v", o, e)
		}
	}
	for _, patch := range []string{`{"mode":"off"}`, `{"auto_route":false}`, `{"mode":"fixed","address":"bb"}`} {
		if o, e := parseSpatial([]byte(patch), opts); e != nil || o.AutoRoute {
			t.Errorf("inherited selection: %+v, %v", o, e)
		}
	}
	if _, err := parseSpatial([]byte(`{"mode":"fixed","auto_route":true}`), defaults); err == nil {
		t.Fatal("accepted automatic route without AirPods")
	}
}

func TestBluetoothBurstUsesSampleClock(t *testing.T) {
	rt := deviceRuntime{}
	now := time.Now()
	stamp := uint64(12_000_000_000)
	period := uint64(39_808_000)
	f := headtrack.New(1, 0)
	at := now
	update := func(rate int16) headtrack.Orientation {
		dt := rt.sampleInterval(at, stamp)
		if dt <= 0 || dt > .041 {
			t.Fatalf("used packet arrival interval: %v", dt)
		}
		stamp += period
		return f.UpdateRate([6]int16{0, 0, 0, 0, 1040, 0}, rate, dt)
	}
	update(0)
	if err := f.Calibrate("guided"); err != nil {
		t.Fatal(err)
	}
	for _, rate := range []int16{-235, 235} {
		start := now
		for i := 1; i <= 33; i++ {
			now = start.Add(time.Duration(i) * time.Duration(period))
			at = now
			if i <= 7 {
				at = start.Add(273*time.Millisecond + time.Duration(i)*time.Microsecond)
			}
			if i <= 25 {
				update(rate)
			} else {
				update(0)
			}
			if i == 1 && at.Sub(rt.headAt) < spatial.Idle {
				t.Fatal("a buffered observation looked fresh")
			}
		}
	}
	if f.Calibration() != "calibrated" {
		t.Fatalf("burst lost calibration: %s", f.Calibration())
	}
	if dt := rt.sampleInterval(at.Add(time.Second), stamp); dt <= headtrack.MaxGap && dt > 0 {
		t.Fatal("integrated across a host stall")
	}
}

func TestMotionClockDiscontinuity(t *testing.T) {
	t0 := time.Now()
	for _, stamp := range []uint64{500, 1_000, 1_000_000_000} {
		rt := deviceRuntime{}
		rt.sampleInterval(t0, 1_000)
		if dt := rt.sampleInterval(t0.Add(40*time.Millisecond), stamp); dt > 0 && dt <= headtrack.MaxGap {
			t.Fatalf("integrated reset or gap: %v", dt)
		}
		invalidateSensors(&rt)
		if rt.sensorNS != 0 || !rt.headAt.IsZero() {
			t.Fatal("stale clock across sessions")
		}
	}
	rt := deviceRuntime{}
	rt.sampleInterval(t0, 0)
	if dt := rt.sampleInterval(t0.Add(50*time.Millisecond), 0); dt != .05 {
		t.Errorf("legacy arrival interval %v", dt)
	}
}
