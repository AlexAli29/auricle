package spatial

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeBank(t *testing.T, dir string, azimuths []int) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, az := range azimuths {
		name := filepath.Join(dir, pad3(az)+".wav")
		if err := os.WriteFile(name, []byte("stub"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func pad3(v int) string {
	return string([]byte{byte('0' + v/100), byte('0' + (v/10)%10), byte('0' + v%10)})
}

func TestBankCompleteAcceptsUniformBank(t *testing.T) {
	dir := t.TempDir()
	var az []int
	for a := 0; a < 360; a += 15 {
		az = append(az, a)
	}
	writeBank(t, dir, az)
	if !bankComplete(dir) {
		t.Error("a full 24-direction bank should be accepted")
	}
}

func TestBankCompleteRejectsPartialBank(t *testing.T) {
	// An interrupted generation leaves a gap; regenerating is correct, because
	// the panner assumes uniform spacing.
	dir := t.TempDir()
	writeBank(t, dir, []int{0, 15, 30, 45, 60})
	if bankComplete(dir) {
		t.Error("a bank with a gap must be rejected")
	}
}

func TestBankCompleteRejectsMissingDirectory(t *testing.T) {
	if bankComplete(filepath.Join(t.TempDir(), "absent")) {
		t.Error("a missing bank must be rejected")
	}
}

func TestBankCompleteRejectsNonUniformSpacing(t *testing.T) {
	dir := t.TempDir()
	writeBank(t, dir, []int{0, 90, 180, 200})
	if bankComplete(dir) {
		t.Error("non-uniform directions must be rejected")
	}
}

func TestConfStaleWhenAbsent(t *testing.T) {
	dir := t.TempDir()
	stale, err := confStale(filepath.Join(dir, "none.conf"), dir)
	if err != nil {
		t.Fatal(err)
	}
	if !stale {
		t.Error("a missing config must count as stale")
	}
}

func TestConfStaleWhenOlderThanBank(t *testing.T) {
	dir := t.TempDir()
	conf := filepath.Join(dir, "spatial.conf")
	if err := os.WriteFile(conf, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	bank := filepath.Join(dir, "hrir")
	if err := os.MkdirAll(bank, 0o755); err != nil {
		t.Fatal(err)
	}
	// Backdate the config: created in the same instant the timestamps tie,
	// and a tie is not staleness.
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(conf, old, old); err != nil {
		t.Fatal(err)
	}
	// A regenerated bank must force a regenerated config, or the graph would
	// point at responses that no longer match.
	stale, err := confStale(conf, bank)
	if err != nil {
		t.Fatal(err)
	}
	if !stale {
		t.Error("a config older than the bank must be regenerated")
	}
}

func TestMissingErrorCarriesAFix(t *testing.T) {
	m := &Missing{What: "thing absent", Fix: "install thing"}
	if got := m.Error(); got != "thing absent: install thing" {
		t.Errorf("got %q", got)
	}
}

func TestDefaultPathsHonoursXDG(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", "/tmp/xdgdata")
	t.Setenv("XDG_CONFIG_HOME", "/tmp/xdgconf")
	// A stub so resolution does not depend on where the test is run from.
	stub := t.TempDir()
	if err := os.WriteFile(filepath.Join(stub, "build-hrir-bank.py"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("AURICLE_SCRIPTS", stub)
	p, err := DefaultPaths()
	if err != nil {
		t.Fatal(err)
	}
	if p.Bank != "/tmp/xdgdata/auricle/hrir" {
		t.Errorf("bank = %s", p.Bank)
	}
	if p.Conf != "/tmp/xdgconf/auricle/spatial.conf" {
		t.Errorf("conf = %s", p.Conf)
	}
}

func TestRunnerRejectsMissingConfig(t *testing.T) {
	r := NewRunner(filepath.Join(t.TempDir(), "absent.conf"))
	if _, err := r.Start(t.Context()); err == nil {
		t.Error("starting with no config must fail")
	}
	if r.Running() {
		t.Error("a failed start must not report itself running")
	}
	if err := r.Stop(); err != nil {
		t.Errorf("Stop on a never-started runner: %v", err)
	}
}

func TestFindSOFAHonoursOverride(t *testing.T) {
	// An override must win, so a distribution we have not anticipated never
	// leaves the user stuck.
	dir := t.TempDir()
	f := filepath.Join(dir, "custom.sofa")
	if err := os.WriteFile(f, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("AURICLE_SOFA", f)
	if got := findSOFA(); got != f {
		t.Errorf("findSOFA() = %q, want the override %q", got, f)
	}
}

func TestFindSOFAIgnoresBadOverride(t *testing.T) {
	// A stale override must fall through to the search rather than disabling
	// the feature outright.
	t.Setenv("AURICLE_SOFA", filepath.Join(t.TempDir(), "absent.sofa"))
	got := findSOFA()
	if got != "" && !fileExists(got) {
		t.Errorf("findSOFA() returned a nonexistent path %q", got)
	}
}

func TestFindSOFAPrefersDefaultThenSortsDeterministically(t *testing.T) {
	dir := t.TempDir()
	for _, n := range []string{"zeta.sofa", "alpha.sofa"} {
		if err := os.WriteFile(filepath.Join(dir, n), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	old := sofaDirs
	sofaDirs = []string{dir}
	t.Cleanup(func() { sofaDirs = old })
	t.Setenv("AURICLE_SOFA", "")

	// With no default.sofa the choice must be stable: silently switching
	// datasets between runs would change how audio sounds.
	first := findSOFA()
	if first != filepath.Join(dir, "alpha.sofa") {
		t.Errorf("expected the alphabetically first dataset, got %q", first)
	}

	def := filepath.Join(dir, preferredSofa)
	if err := os.WriteFile(def, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := findSOFA(); got != def {
		t.Errorf("default.sofa should win, got %q", got)
	}
}

func TestPackageHintMatchesDistro(t *testing.T) {
	cases := map[string]string{
		"ID=ubuntu\n":                    "deb-pkg",
		"ID=debian\n":                    "deb-pkg",
		"ID=fedora\n":                    "rpm-pkg",
		"ID=arch\n":                      "arch-pkg",
		"ID=manjaro\n":                   "arch-pkg",
		"ID=linuxmint\nID_LIKE=ubuntu\n": "deb-pkg",
		// ID_LIKE is the fallback for derivatives we do not list by name.
		"ID=nobara\nID_LIKE=fedora\n": "rpm-pkg",
	}
	for content, want := range cases {
		dir := t.TempDir()
		f := filepath.Join(dir, "os-release")
		if err := os.WriteFile(f, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		old := osRelease
		osRelease = f
		got := packageHint("deb-pkg", "rpm-pkg", "arch-pkg")
		osRelease = old
		if got != want {
			t.Errorf("os-release %q gave %q, want %q", content, got, want)
		}
	}
}

func TestPackageHintNamesAllWhenDistroUnknown(t *testing.T) {
	old := osRelease
	osRelease = filepath.Join(t.TempDir(), "absent")
	defer func() { osRelease = old }()
	// Guessing one package name would send the user after something that does
	// not exist on their system; listing all of them is honest.
	got := packageHint("deb-pkg", "rpm-pkg", "arch-pkg")
	for _, want := range []string{"deb-pkg", "rpm-pkg", "arch-pkg"} {
		if !strings.Contains(got, want) {
			t.Errorf("hint %q should mention %q", got, want)
		}
	}
}
