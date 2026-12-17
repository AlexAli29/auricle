package daemon

import (
	"github.com/AlexAli29/auricle/internal/spatial"
	"testing"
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
