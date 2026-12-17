package spatial_test

import (
	"encoding/binary"
	"errors"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/AlexAli29/auricle/internal/spatial"
)

// The tests own an isolated graph. Never steer the listener's active sink,
// write to their XDG directories, or allow auto-routing to physical devices.
func privateServer(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("XDG_RUNTIME_DIR", dir)
	t.Setenv("PIPEWIRE_RUNTIME_DIR", dir)
	t.Setenv("PIPEWIRE_REMOTE", "pipewire-0")
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("XDG_DATA_HOME", dir)
	scripts, err := filepath.Abs("../../scripts")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("AURICLE_SCRIPTS", scripts)
	if err := spatial.CheckPrerequisites(); err != nil {
		t.Skipf("prerequisites unavailable: %v", err)
	}
	cmd := exec.Command("pipewire")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Signal(os.Interrupt); _ = cmd.Wait() })
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(filepath.Join(dir, "pipewire-0")); err == nil {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("private PipeWire server did not start")
}

// TestLiveRenderer exercises the production path end to end: provision the
// generated artefacts, start the graph, discover it, steer it, shut it down.
// It skips when the machine cannot support the feature, so `go test ./...`
// stays green without audio, but where it does run it is the only test that
// proves what a fake connection cannot -- that the node is found by
// capability, the bank reads back correctly, and PipeWire accepts our writes.
func TestLiveRenderer(t *testing.T) {
	privateServer(t)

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

	testImpulse(t, paths.Bank)
	conf := paths.Conf
	if err := spatial.Provision(t.Context(), paths); err != nil || paths.Conf != conf {
		t.Fatalf("idempotency: %v %s", err, paths.Conf)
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

	// pw-cli silently accepts malformed commands. Verify both sides of
	// the gain transfer after a full bank step before the fast sweep.
	for range 3 {
		if _, err := st.Update(15); err != nil {
			t.Fatal(err)
		}
	}
	verifyGain(t, g.Node, "m015:Gain 1", "1.000000")
	verifyGain(t, g.Node, "m030:Gain 1", "0.000000")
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
	privateServer(t)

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

func verifyGain(t *testing.T, node int, name, value string) {
	t.Helper()
	pattern := regexp.MustCompile(`"` + regexp.QuoteMeta(name) + `"\s+Float\s+` + regexp.QuoteMeta(value))
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		props, err := exec.Command("pw-cli", "enum-params", strconv.Itoa(node), "Props").Output()
		if err != nil {
			t.Fatal(err)
		}
		if pattern.Match(props) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("control %s never reached %s", name, value)
}

func testImpulse(t *testing.T, bank string) {
	t.Helper()
	for _, az := range []string{"000", "090", "270"} {
		data, err := os.ReadFile(filepath.Join(bank, az+".wav"))
		if err != nil {
			t.Fatal(err)
		}
		if len(data) < 44 || string(data[0:4]) != "RIFF" || binary.LittleEndian.Uint32(data[24:]) != 48000 {
			t.Fatalf("invalid HRIR %s", az)
		}
		var peaks [2]int
		for ear := range 2 {
			var peak, re, im float64
			for i := 0; i < (len(data)-44)/4; i++ {
				sample := float64(int16(binary.LittleEndian.Uint16(data[44+4*i+2*ear:]))) / 32768
				if math.Abs(sample) > peak {
					peak = math.Abs(sample)
					peaks[ear] = i
				}
				phi := 2 * math.Pi * float64(i) * 60 / 48000
				re += sample * math.Cos(phi)
				im += sample * math.Sin(phi)
			}
			if gain := math.Hypot(re, im); gain < 0.35 || gain > 0.65 {
				t.Errorf("%s ear %d bass gain %.3f", az, ear, gain)
			}
			if peaks[ear] >= 480 {
				t.Errorf("%s peak arrives after 10ms", az)
			}
		}
		if az == "090" && peaks[0] >= peaks[1] || az == "270" && peaks[0] <= peaks[1] {
			t.Errorf("reversed ears at %s: %v", az, peaks)
		}
		t.Logf("HRIR %s peak at %v samples, 48 kHz", az, peaks)
	}
}

func TestLiveModesAndMultichannel(t *testing.T) {
	privateServer(t)
	c := spatial.NewController(quiet())
	t.Cleanup(func() { _ = c.Close() })
	opts := spatial.Options{Mode: "fixed", Address: "A", Intensity: 80, Layout: "5.1", HRTF: "default"}
	for _, layout := range []string{"5.1", "7.1"} {
		opts.Layout = layout
		if err := c.Configure(t.Context(), opts); err != nil {
			t.Fatalf("layout %s: %v", layout, err)
		}
		g, err := spatial.FindGraph()
		if err != nil {
			t.Fatal(err)
		}
		verifyGain(t, g.Node, "m000:Gain 3", "1.000000")
		if layout == "7.1" {
			verifyGain(t, g.Node, "m090:Gain 7", "1.000000")
			verifyGain(t, g.Node, "blendL:Gain 1", "0.320000")
		}
		c.PoseFrom("A", 90)
		if c.Status().Tracking {
			t.Fatal("fixed mode accepted pose")
		}
	}
	opts.Mode = "tracked"
	if err := c.Configure(t.Context(), opts); err != nil {
		t.Fatal(err)
	}
	c.PoseFrom("B", 90)
	if c.Status().Tracking {
		t.Fatal("another accessory steered the graph")
	}
	g, err := spatial.FindGraph()
	if err != nil {
		t.Fatal(err)
	}
	c.PoseFrom("A", 15)
	if !c.Status().Tracking {
		t.Fatal("missing fresh tracking status")
	}
	verifyGain(t, g.Node, "m015:Gain 1", "1.000000")
	verifyGain(t, g.Node, "m345:Gain 3", "1.000000")
	verifyGain(t, g.Node, "m030:Gain 1", "1.000000")
	if c.Status().Tracking {
		t.Fatal("stale tracking state")
	}
	opts.HRTF = "../unauthorized.sofa"
	if err := c.Configure(t.Context(), opts); err == nil || !c.Active() {
		t.Fatal("bad profile changed graph")
	}
	opts.HRTF = "default"
	opts.Intensity = 0
	var readers sync.WaitGroup
	for i := range 3 {
		readers.Go(func() {
			for range 100 {
				c.PoseFrom("A", float64(i))
				_ = c.Status()
			}
		})
	}
	if err := c.Configure(t.Context(), opts); err != nil {
		t.Fatal(err)
	}
	readers.Wait()
	verifyGain(t, g.Node, "blendR:Gain 1", "0.000000")
	verifyGain(t, g.Node, "blendR:Gain 2", "0.400000")
}

func TestLiveEqualizer(t *testing.T) {
	privateServer(t)
	c := spatial.NewController(quiet())
	t.Cleanup(func() { _ = c.Close() })
	opts := spatial.Options{Mode: "fixed", Layout: "stereo", Intensity: 100, HRTF: "default"}
	var activeNode int
	for _, eq := range [][3]int{{}, {-6, 1, 6}, {2, 0, -1}, {}} {
		opts.EQ = eq
		if err := c.Configure(t.Context(), opts); err != nil {
			t.Fatal(err)
		}
		g, err := spatial.FindGraph()
		if err != nil {
			t.Fatal(err)
		}
		if !c.Active() || c.Status().EQ != eq {
			t.Fatalf("status: %+v", c.Status())
		}
		if eq == [3]int{} {
			props, err := exec.Command("pw-cli", "enum-params", strconv.Itoa(g.Node), "Props").Output()
			if err != nil {
				t.Fatal(err)
			}
			if regexp.MustCompile(`eq[LR][012]:`).Match(props) {
				t.Fatal("flat graph includes EQ nodes")
			}
			continue
		}
		if activeNode != 0 && activeNode != g.Node {
			t.Fatal("live EQ patch replaced the graph")
		}
		activeNode = g.Node
		for i, gain := range eq {
			for _, ear := range []string{"L", "R"} {
				node := "eq" + ear + strconv.Itoa(i)
				verifyGain(t, g.Node, node+":Gain", strconv.Itoa(gain)+".000000")
				verifyGain(t, g.Node, node+":Freq", []string{"100.000000", "1000.000000", "8000.000000"}[i])
			}
		}
	}
}
