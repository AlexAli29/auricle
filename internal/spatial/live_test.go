package spatial_test

import (
	"errors"
	"testing"
	"time"

	"github.com/AlexAli29/auricle/internal/spatial"
)

// TestLiveRenderer exercises the production path end to end: provision the
// generated artefacts, start the graph, discover it, steer it, shut it down.
// It skips when the machine cannot support the feature, so `go test ./...`
// stays green without audio, but where it does run it is the only test that
// proves what a fake connection cannot -- that the node is found by
// capability, the bank reads back correctly, and PipeWire accepts our writes.
func TestLiveRenderer(t *testing.T) {
	if err := spatial.CheckPrerequisites(); err != nil {
		t.Skipf("prerequisites unavailable: %v", err)
	}

	paths, err := spatial.DefaultPaths()
	if err != nil {
		t.Skipf("cannot resolve paths: %v", err)
	}

	// Idempotent: with the bank already built this returns without spawning
	// anything.
	if err := spatial.Provision(t.Context(), paths); err != nil {
		var missing *spatial.Missing
		if errors.As(err, &missing) {
			t.Skipf("cannot provision: %v", err)
		}
		t.Fatalf("Provision: %v", err)
	}

	runner := spatial.NewRunner(paths.Conf)
	g, err := runner.Start(t.Context())
	if err != nil {
		t.Fatalf("starting the graph: %v", err)
	}
	t.Cleanup(func() {
		if err := runner.Stop(); err != nil {
			t.Errorf("Stop: %v", err)
		}
	})

	t.Logf("graph node %d, %d directions", g.Node, len(g.Azimuths))

	if !runner.Running() {
		t.Fatal("graph should be running after a successful Start")
	}

	// A misparse of the control names would show up as a non-uniform bank.
	if len(g.Azimuths) < 4 || 360%len(g.Azimuths) != 0 {
		t.Fatalf("implausible bank: %v", g.Azimuths)
	}
	step := 360 / len(g.Azimuths)
	for i, az := range g.Azimuths {
		if az != i*step {
			t.Fatalf("direction %d is %d, expected %d -- control names were "+
				"misread", i, az, i*step)
		}
	}

	p, err := spatial.NewPanner(g.Azimuths, spatial.StereoSpeakers)
	if err != nil {
		t.Fatalf("NewPanner with the discovered bank: %v", err)
	}
	conn, err := spatial.Dial(g.Node)
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	st, err := spatial.NewSteerer(p, conn)
	if err != nil {
		t.Fatalf("NewSteerer: %v", err)
	}
	if err := st.Enable(); err != nil {
		t.Fatalf("Enable: %v", err)
	}

	// Sweep a full turn at the sensor's real rate. pw-cli ignores a malformed
	// command silently, so the assertion is that steering stays healthy.
	for i := range 50 {
		if _, err := st.Update(float64(i) * 7.2); err != nil {
			t.Fatalf("Update %d: %v", i, err)
		}
		time.Sleep(4 * time.Millisecond)
	}
	if !st.Enabled() {
		t.Errorf("steerer disabled itself mid-sweep: %v", st.Err())
	}
	if err := st.Stop(); err != nil {
		t.Errorf("steerer Stop: %v", err)
	}
}

// TestLiveController drives the feature the way the daemon will: enable,
// stream poses, disable. It is the closest thing to a shipped-feature test.
func TestLiveController(t *testing.T) {
	if err := spatial.CheckPrerequisites(); err != nil {
		t.Skipf("prerequisites unavailable: %v", err)
	}

	c := spatial.NewController(quiet())
	if err := c.Enable(t.Context()); err != nil {
		var missing *spatial.Missing
		if errors.As(err, &missing) {
			t.Skipf("cannot enable: %v", err)
		}
		t.Fatalf("Enable: %v", err)
	}
	t.Cleanup(func() { _ = c.Close() })

	if !c.Active() {
		t.Fatalf("controller should be active after Enable: %+v", c.Status())
	}
	st := c.Status()
	if st.Sink != spatial.SinkName {
		t.Errorf("status sink = %q, want %q", st.Sink, spatial.SinkName)
	}
	if !st.Available || st.Reason != "" {
		t.Errorf("an active feature should report available: %+v", st)
	}

	// A full turn at the sensor's rate, then a polarity flip mid-stream.
	for i := range 40 {
		c.Pose(float64(i) * 9)
		time.Sleep(3 * time.Millisecond)
	}
	c.SetSign(spatial.SignInverted)
	for i := range 20 {
		c.Pose(float64(i) * 9)
		time.Sleep(3 * time.Millisecond)
	}
	c.Recentre()

	if !c.Active() {
		t.Errorf("steering died mid-stream: %+v", c.Status())
	}

	if err := c.Disable(); err != nil {
		t.Fatalf("Disable: %v", err)
	}
	if c.Active() || c.Enabled() {
		t.Error("controller should be off after Disable")
	}
	// Enabling again must work: the graph and sink are recreated from scratch.
	if err := c.Enable(t.Context()); err != nil {
		t.Fatalf("re-enable: %v", err)
	}
	if !c.Active() {
		t.Errorf("re-enable did not activate: %+v", c.Status())
	}
}
