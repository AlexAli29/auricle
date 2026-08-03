package spatial_test

import (
	"errors"
	"math"
	"testing"

	"github.com/AlexAli29/auricle/internal/spatial"
)

// fakeConn records what would reach the graph.
type fakeConn struct {
	writes  [][]spatial.Gain
	err     error
	closed  bool
	nWrites int
}

func (f *fakeConn) Write(g []spatial.Gain) error {
	f.nWrites++
	if f.err != nil {
		return f.err
	}
	cp := make([]spatial.Gain, len(g))
	copy(cp, g)
	f.writes = append(f.writes, cp)
	return nil
}

func (f *fakeConn) Close() error { f.closed = true; return nil }

// stage reconstructs the stage angle from the most recent writes by finding
// which bank direction carries the left speaker.
func (f *fakeConn) stage(t *testing.T) float64 {
	t.Helper()
	latest := map[string]float64{}
	for _, w := range f.writes {
		for _, g := range w {
			latest[g.Control] = g.Value
		}
	}
	var sum, weight float64
	for az := 0; az < 360; az += 15 {
		v := latest[control(az, 1)]
		if v <= 0 {
			continue
		}
		// Unwrap around the +30 speaker so averaging does not straddle 0/360.
		a := float64(az)
		if a > 180 {
			a -= 360
		}
		sum += a * v
		weight += v
	}
	if weight == 0 {
		t.Fatal("no active left-channel gain in any write")
	}
	// The stage angle is the speaker's nominal position minus where it landed.
	return 30 - sum/weight
}

func control(az, slot int) string {
	return string(rune('m')) + pad(az) + ":Gain " + string(rune('0'+slot))
}

func pad(v int) string {
	d := []byte{byte('0' + v/100), byte('0' + (v/10)%10), byte('0' + v%10)}
	return string(d)
}

func newSteerer(t *testing.T) (*spatial.Steerer, *fakeConn) {
	t.Helper()
	p, err := spatial.NewPanner(bank24(), spatial.StereoSpeakers)
	if err != nil {
		t.Fatalf("panner: %v", err)
	}
	c := &fakeConn{}
	s, err := spatial.NewSteerer(p, c)
	if err != nil {
		t.Fatalf("steerer: %v", err)
	}
	return s, c
}

func TestEnableCentresTheStage(t *testing.T) {
	s, c := newSteerer(t)
	if err := s.Enable(); err != nil {
		t.Fatalf("Enable: %v", err)
	}
	// Enabling must write a known pose, not trust the config defaults.
	if len(c.writes) == 0 {
		t.Fatal("Enable wrote nothing; the graph would keep its old pose")
	}
	if got := c.stage(t); math.Abs(got) > 0.01 {
		t.Errorf("stage should be centred after Enable, got %.2f", got)
	}
}

func TestPosesAreIgnoredWhileDisabled(t *testing.T) {
	s, c := newSteerer(t)
	if _, err := s.Update(45); err != nil {
		t.Fatalf("Update: %v", err)
	}
	if c.nWrites != 0 {
		t.Errorf("disabled steerer wrote %d times, want 0", c.nWrites)
	}
}

func TestStageFollowsHeadOverTime(t *testing.T) {
	s, _ := newSteerer(t)
	mustEnable(t, s)
	// Rate limiting means one big pose takes several updates to reach.
	var last float64
	for range 20 {
		got, err := s.Update(60)
		if err != nil {
			t.Fatalf("Update: %v", err)
		}
		last = got
	}
	if math.Abs(last-60) > 0.01 {
		t.Errorf("stage should reach the pose, got %.2f want 60", last)
	}
}

func TestSingleUpdateCannotJump(t *testing.T) {
	s, _ := newSteerer(t)
	mustEnable(t, s)
	// A stalled stream resuming, or a re-centre, must not snap the crossfade.
	got, err := s.Update(180)
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	if math.Abs(got) > 10.001 {
		t.Errorf("stage moved %.2f in one update, want at most 10", got)
	}
}

func TestInvertedSignMirrorsTheStage(t *testing.T) {
	s, _ := newSteerer(t)
	mustEnable(t, s)
	s.SetSign(spatial.SignInverted)
	var got float64
	for range 20 {
		got, _ = s.Update(45)
	}
	// With the polarity flipped the same reported yaw must move the stage the
	// other way, or head tracking would feel backwards.
	if math.Abs(got+45) > 0.01 {
		t.Errorf("inverted sign gave %.2f, want -45", got)
	}
	if s.Sign() != spatial.SignInverted {
		t.Error("Sign() should report the inversion")
	}
}

func TestSignChangeDoesNotSnap(t *testing.T) {
	s, _ := newSteerer(t)
	mustEnable(t, s)
	for range 20 {
		s.Update(40)
	}
	s.SetSign(spatial.SignInverted)
	got, _ := s.Update(40)
	// Mirroring is an 80 degree move; it must be rate limited like any other.
	if math.Abs(got-(-40)) < 1 {
		t.Errorf("stage snapped straight to %.2f after a sign change", got)
	}
}

func TestGarbagePosesAreIgnored(t *testing.T) {
	s, _ := newSteerer(t)
	mustEnable(t, s)
	for range 5 {
		s.Update(10)
	}
	before, _ := s.Update(10)
	for _, bad := range []float64{math.NaN(), math.Inf(1), math.Inf(-1)} {
		got, err := s.Update(bad)
		if err != nil {
			t.Fatalf("Update(%v): %v", bad, err)
		}
		if got != before {
			t.Errorf("Update(%v) moved the stage to %.2f", bad, got)
		}
	}
}

func TestStillHeadStopsWriting(t *testing.T) {
	s, c := newSteerer(t)
	mustEnable(t, s)
	for range 30 {
		s.Update(0)
	}
	n := c.nWrites
	for range 100 {
		s.Update(0)
	}
	// A motionless head should cost nothing: 25 Hz of identical writes would
	// be pure waste.
	if c.nWrites != n {
		t.Errorf("a still head produced %d extra writes", c.nWrites-n)
	}
}

func TestDisableReturnsToCentre(t *testing.T) {
	s, c := newSteerer(t)
	mustEnable(t, s)
	for range 20 {
		s.Update(90)
	}
	if err := s.Disable(); err != nil {
		t.Fatalf("Disable: %v", err)
	}
	// Leaving the stage off to one side would make plain stereo sound broken.
	if got := c.stage(t); math.Abs(got) > 0.01 {
		t.Errorf("stage should be centred after Disable, got %.2f", got)
	}
	if s.Enabled() {
		t.Error("Enabled() should be false after Disable")
	}
}

func TestWriteFailureStopsAndReportsWhy(t *testing.T) {
	s, c := newSteerer(t)
	mustEnable(t, s)
	boom := errors.New("graph went away")
	c.err = boom

	if _, err := s.Update(30); err == nil {
		t.Fatal("Update should surface a write failure")
	}
	if s.Enabled() {
		t.Error("a failed steerer must not report itself enabled")
	}
	if err := s.Err(); err == nil || !errors.Is(err, boom) {
		t.Errorf("Err() should wrap the cause, got %v", err)
	}
	// It must not hammer a dead transport on every subsequent pose.
	n := c.nWrites
	for i := range 50 {
		s.Update(float64(i))
	}
	if c.nWrites != n {
		t.Errorf("kept writing after failure: %d extra attempts", c.nWrites-n)
	}
}

func TestStopClosesAndCentres(t *testing.T) {
	s, c := newSteerer(t)
	mustEnable(t, s)
	for range 10 {
		s.Update(45)
	}
	if err := s.Stop(); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if !c.closed {
		t.Error("Stop should close the connection")
	}
	if got := c.stage(t); math.Abs(got) > 0.01 {
		t.Errorf("Stop should centre the stage, got %.2f", got)
	}
}

func TestRecentreMovesToCentreImmediately(t *testing.T) {
	s, c := newSteerer(t)
	mustEnable(t, s)
	for range 20 {
		s.Update(75)
	}
	if err := s.Recentre(); err != nil {
		t.Fatalf("Recentre: %v", err)
	}
	if got := c.stage(t); math.Abs(got) > 0.01 {
		t.Errorf("Recentre should centre the stage, got %.2f", got)
	}
}

func TestConstructorRejectsMissingParts(t *testing.T) {
	p, _ := spatial.NewPanner(bank24(), spatial.StereoSpeakers)
	if _, err := spatial.NewSteerer(nil, &fakeConn{}); err == nil {
		t.Error("nil panner must be rejected")
	}
	if _, err := spatial.NewSteerer(p, nil); err == nil {
		t.Error("nil conn must be rejected")
	}
}

func mustEnable(t *testing.T, s *spatial.Steerer) {
	t.Helper()
	if err := s.Enable(); err != nil {
		t.Fatalf("Enable: %v", err)
	}
}
