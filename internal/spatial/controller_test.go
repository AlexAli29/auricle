package spatial_test

import (
	"log/slog"
	"testing"

	"github.com/AlexAli29/auricle/internal/spatial"
)

func quiet() *slog.Logger {
	return slog.New(slog.DiscardHandler)
}

func TestControllerStartsInert(t *testing.T) {
	// Constructing must not touch PipeWire or generate anything, so the daemon
	// can hold one on a machine that cannot support the feature.
	c := spatial.NewController(quiet())
	if c.Enabled() {
		t.Error("a new controller must not be enabled")
	}
	if c.Active() {
		t.Error("a new controller must not be active")
	}
}

func TestPoseIsIgnoredWhileDisabled(t *testing.T) {
	// The daemon feeds poses unconditionally from the sensor stream, so this
	// must be safe and silent rather than an error to guard against.
	c := spatial.NewController(quiet())
	for i := range 100 {
		c.Pose(float64(i))
	}
	if c.Active() {
		t.Error("poses must not activate a disabled controller")
	}
}

func TestSignAndRecentreAreSafeWhenOff(t *testing.T) {
	c := spatial.NewController(quiet())
	c.SetSign(spatial.SignInverted)
	c.Recentre()
	c.Tick()
	if c.Active() {
		t.Error("controller should still be inactive")
	}
}

func TestDisableIsIdempotent(t *testing.T) {
	c := spatial.NewController(quiet())
	for range 3 {
		if err := c.Disable(); err != nil {
			t.Fatalf("Disable: %v", err)
		}
	}
}

func TestStatusExplainsUnavailability(t *testing.T) {
	c := spatial.NewController(quiet())
	s := c.Status()
	if s.Enabled || s.Active {
		t.Error("status should report the feature off")
	}
	// Either the machine supports it, or the status must say why not -- a
	// switch that cannot work with no explanation is the failure mode this
	// guards against.
	if !s.Available && s.Reason == "" {
		t.Error("an unavailable feature must carry a reason")
	}
	if s.Reason != "" && s.Fix == "" {
		t.Errorf("reason %q should come with a fix", s.Reason)
	}
}

func TestCloseOnUnstartedController(t *testing.T) {
	c := spatial.NewController(quiet())
	if err := c.Close(); err != nil {
		t.Errorf("Close: %v", err)
	}
}
