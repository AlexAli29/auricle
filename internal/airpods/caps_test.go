package airpods

import "testing"

func TestHeadTrackingOnlyOnModelsWithMotionSensors(t *testing.T) {
	// The first two AirPods generations have no motion sensors, so head-tracked
	// spatial audio cannot work on them. Offering it would promise something the
	// hardware cannot do -- which is exactly the bug this pins: the Spatial
	// Audio toggle was shown on AirPods (2nd generation).
	for pid, name := range map[uint16]string{
		0x2002: "AirPods (1st generation)",
		0x200F: "AirPods (2nd generation)",
	} {
		m, ok := modelsByProduct[pid]
		if !ok {
			t.Fatalf("%s (%#04x) missing from the model table", name, pid)
		}
		if m.Caps.HeadTracking {
			t.Errorf("%s must not claim head tracking: it has no motion sensors", name)
		}
	}

	// AirPods Pro 3 is the model every sensor finding was measured on, so if
	// anything must report head tracking it is this one.
	if m, ok := modelsByProduct[0x2027]; !ok {
		t.Fatal("AirPods Pro 3 (0x2027) missing from the model table")
	} else if !m.Caps.HeadTracking {
		t.Error("AirPods Pro 3 must report head tracking; it is the verified model")
	}
}

func TestEveryHeadTrackingModelAlsoDetectsEars(t *testing.T) {
	// Motion sensing and in-ear detection come from the same sensor package on
	// every model Apple ships, so head tracking without ear detection would
	// indicate a typo in the table rather than a real product.
	for pid, m := range modelsByProduct {
		if m.Caps.HeadTracking && !m.Caps.EarDetection {
			t.Errorf("%s (%#04x) claims head tracking but not ear detection",
				m.Name, pid)
		}
	}
}
