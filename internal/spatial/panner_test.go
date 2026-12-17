package spatial_test

import (
	"math"
	"testing"

	"github.com/AlexAli29/auricle/internal/spatial"
)

// bank24 mirrors the 15-degree bank scripts/build-hrir-bank.py produces.
func bank24() []int {
	az := make([]int, 0, 24)
	for a := 0; a < 360; a += 15 {
		az = append(az, a)
	}
	return az
}

func newPanner(t *testing.T) *spatial.Panner {
	t.Helper()
	p, err := spatial.NewPanner(bank24(), spatial.StereoSpeakers)
	if err != nil {
		t.Fatalf("NewPanner: %v", err)
	}
	return p
}

func gainMap(gs []spatial.Gain) map[string]float64 {
	m := make(map[string]float64, len(gs))
	for _, g := range gs {
		m[g.Control] = g.Value
	}
	return m
}

// slotTotal is how much signal one speaker distributes across the bank.
// Linear panning between two neighbours must always sum to exactly 1,
// otherwise the source changes loudness as the head turns.
func slotTotal(gs []spatial.Gain, slot string) float64 {
	var sum float64
	for _, g := range gs {
		if len(g.Control) > 0 && g.Control[len(g.Control)-1:] == slot {
			sum += g.Value
		}
	}
	return sum
}

func TestLoudnessConstantThroughFullRotation(t *testing.T) {
	p := newPanner(t)
	// Half-degree steps land both on bank directions and between them.
	for yaw := -360.0; yaw <= 360.0; yaw += 0.5 {
		gs := p.Gains(yaw)
		for _, slot := range []string{"1", "2"} {
			if total := slotTotal(gs, slot); math.Abs(total-1) > 1e-9 {
				t.Fatalf("yaw %.1f slot %s: gains sum to %.6f, want 1 "+
					"(the source would change loudness as the head turns)",
					yaw, slot, total)
			}
		}
	}
}

func TestSpeakerLandsOnExactBankDirection(t *testing.T) {
	p := newPanner(t)
	// The left speaker sits at +30, itself a bank direction, so with the head
	// forward all of its signal belongs to that one convolver pair.
	g := gainMap(p.Gains(0))
	if v := g["m030:Gain 1"]; math.Abs(v-1) > 1e-9 {
		t.Errorf("left speaker at its own bank direction should be 1.0, got %.6f", v)
	}
	for _, other := range []string{"m015:Gain 1", "m045:Gain 1", "m090:Gain 1"} {
		if v := g[other]; v != 0 {
			t.Errorf("%s should be silent, got %.6f", other, v)
		}
	}
	// The right speaker at -30 is bank direction 330.
	if v := g["m330:Gain 2"]; math.Abs(v-1) > 1e-9 {
		t.Errorf("right speaker should be 1.0 at 330 degrees, got %.6f", v)
	}
}

func TestMidpointSplitsEvenlyBetweenNeighbours(t *testing.T) {
	p := newPanner(t)
	// Turning the head 7.5 degrees puts the left speaker exactly between
	// bank directions 15 and 30.
	g := gainMap(p.Gains(7.5))
	for _, c := range []string{"m015:Gain 1", "m030:Gain 1"} {
		if v := g[c]; math.Abs(v-0.5) > 1e-9 {
			t.Errorf("%s should be 0.5 at the midpoint, got %.6f", c, v)
		}
	}
}

func TestTurningLeftMovesTheStageRight(t *testing.T) {
	p := newPanner(t)
	// Positive yaw is a leftward head turn, so a speaker fixed in the room
	// must move to smaller head-relative angles -- i.e. toward the right ear.
	// Getting this backwards inverts head tracking, which is worse than
	// having none, so it is pinned by a test.
	g := gainMap(p.Gains(30))
	if v := g["m000:Gain 1"]; math.Abs(v-1) > 1e-9 {
		t.Errorf("after turning 30 left, the +30 speaker should sit dead "+
			"ahead (m000) with gain 1, got %.6f", v)
	}
	if v := g["m060:Gain 1"]; v != 0 {
		t.Errorf("the speaker must not move further left, m060 got %.6f", v)
	}
}

func TestFullTurnReturnsToStart(t *testing.T) {
	p := newPanner(t)
	a, b := gainMap(p.Gains(12)), gainMap(p.Gains(372))
	for k, v := range a {
		if math.Abs(v-b[k]) > 1e-9 {
			t.Fatalf("%s differs after a full revolution: %.6f vs %.6f", k, v, b[k])
		}
	}
}

func TestOnlyNeighboursAreEverActive(t *testing.T) {
	p := newPanner(t)
	for yaw := 0.0; yaw < 360; yaw += 1.3 {
		for _, slot := range []string{"1", "2"} {
			active := 0
			for _, g := range p.Gains(yaw) {
				if g.Value > 0 && g.Control[len(g.Control)-1:] == slot {
					active++
				}
			}
			if active > 2 {
				t.Fatalf("yaw %.1f slot %s: %d directions active, want at most 2",
					yaw, slot, active)
			}
		}
	}
}

func TestChangedReportsOnlyMovement(t *testing.T) {
	p := newPanner(t)
	if first := p.Changed(0, 1e-4); len(first) != 48 {
		t.Fatalf("first call should report all 48 gains, got %d", len(first))
	}
	if again := p.Changed(0, 1e-4); len(again) != 0 {
		t.Errorf("an unchanged pose should report nothing, got %d", len(again))
	}
	// A small turn may only touch the directions around each speaker.
	moved := p.Changed(3, 1e-4)
	if len(moved) == 0 || len(moved) > 8 {
		t.Errorf("a 3 degree turn should touch a few gains, got %d", len(moved))
	}
}

func TestResetForcesFullRewrite(t *testing.T) {
	p := newPanner(t)
	p.Changed(0, 1e-4)
	p.Reset()
	if all := p.Changed(0, 1e-4); len(all) != 48 {
		t.Errorf("after Reset the whole bank must be rewritten, got %d", len(all))
	}
}

func TestNonUniformBankRejected(t *testing.T) {
	// The crossfade assumes a constant step; a bank with a gap would pan
	// through directions that do not exist.
	if _, err := spatial.NewPanner([]int{0, 15, 30, 200}, spatial.StereoSpeakers); err == nil {
		t.Error("a non-uniform bank must be rejected")
	}
	if _, err := spatial.NewPanner([]int{0, 90}, spatial.StereoSpeakers); err == nil {
		t.Error("too small a bank must be rejected")
	}
}

func TestControlNamesMatchGraph(t *testing.T) {
	// The graph names its mixers m000..m345 with 1-based gain slots; a
	// mismatch here would write to controls that silently do not exist.
	p := newPanner(t)
	want := map[string]bool{"m000:Gain 1": true, "m345:Gain 2": true}
	for _, g := range p.Gains(0) {
		delete(want, g.Control)
	}
	if len(want) != 0 {
		t.Errorf("expected control names missing from output: %v", want)
	}
}

func BenchmarkChangedStereo(b *testing.B) {
	p, err := spatial.NewPanner(bank24(), spatial.StereoSpeakers)
	if err != nil {
		b.Fatal(err)
	}
	p.Changed(0, 1e-3)
	b.ReportAllocs()
	var yaw float64
	for b.Loop() {
		yaw = math.Mod(yaw+1.37, 360)
		_ = p.Changed(yaw, 1e-3)
	}
}
