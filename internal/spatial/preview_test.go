package spatial

import (
	"math"
	"path/filepath"
	"testing"
)

func TestPreview(t *testing.T) {
	if findSOFA() == "" {
		t.Skip("no local SOFA dataset")
	}
	dir := t.TempDir()
	t.Setenv("XDG_DATA_HOME", dir)
	t.Setenv("XDG_CONFIG_HOME", dir)
	scripts, err := filepath.Abs("../../scripts")
	if err != nil {
		t.Fatal(err)
	}
	if err := runScript(t.Context(), scripts, "build-hrir-bank.py", "--sofa", findSOFA(), "--out", dir); err != nil {
		t.Fatal(err)
	}
	dry := cue("ab")
	comparison, err := compare(t.Context(), dir, dry)
	if err != nil {
		t.Fatal(err)
	}
	wet := comparison[len(comparison)-len(dry):]
	if math.Abs(energy(wet)/energy(dry)-1) > 1e-6 || wet[3600] == dry[3600] {
		t.Fatal("A/B must be distinct and RMS-matched")
	}
	for _, kind := range []string{"left", "right"} {
		var ch int
		if kind == "left" {
			ch = 1
		}
		samples := cue(kind)
		if energy(samples) == 0 {
			t.Errorf("silent %s", kind)
		}
		for _, f := range samples {
			if f[ch] != 0 {
				t.Fatalf("%s cue leaked", kind)
			}
		}
	}
	for _, f := range comparison {
		for _, v := range f {
			if math.Abs(v) > 0.15 {
				t.Fatal("A/B headroom")
			}
		}
	}
}
