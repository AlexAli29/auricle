package spatial

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Provisioning and process lifecycle for the spatial renderer.
//
// The renderer needs two generated artefacts before it can run: a bank of
// head-related impulse responses, and a PipeWire filter-chain config wiring
// them into a graph. Both are derived on this machine rather than shipped,
// because the responses come from the SOFA file libmysofa installs and
// redistributing that data is a licensing question we do not need to answer.
//
// Generation is a one-off costing a few seconds, so it happens the first time
// the feature is switched on rather than during install: a package that
// ran filter generation in a postinst would fail on machines where the
// feature is never used.

// Missing reports a prerequisite the renderer cannot work without. It carries
// a fix rather than only a symptom, because "spatial audio unavailable" with
// no reason is the kind of dead end that makes a feature feel broken.
type Missing struct {
	What string
	Fix  string
}

func (m *Missing) Error() string { return m.What + ": " + m.Fix }

// sofaDirs are where distributions install libmysofa's response data. Searched
// in order, and any *.sofa file in one is usable -- listing directories rather
// than exact filenames means a distribution shipping a differently named
// dataset still works, which two hardcoded Debian paths did not.
var sofaDirs = []string{
	"/usr/share/libmysofa",
	"/usr/local/share/libmysofa",
	"/usr/share/sofa",
	"/usr/share/mysofa",
}

// preferredSofa is tried first within a directory: it is the symlink Debian
// and Arch point at their default dataset.
const preferredSofa = "default.sofa"

// osRelease is the file identifying the distribution, overridable for tests.
var osRelease = "/etc/os-release"

// Paths locates the renderer's generated artefacts and the scripts that
// build them.
type Paths struct {
	Bank               string // directory of per-direction impulse responses
	Conf               string // generated PipeWire filter-chain config
	Scripts            string // directory holding the generator scripts
	baseBank, baseConf string
}

// DefaultPaths resolves where things live, honouring the XDG variables.
func DefaultPaths() (*Paths, error) {
	data := os.Getenv("XDG_DATA_HOME")
	if data == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, fmt.Errorf("locating home directory: %w", err)
		}
		data = filepath.Join(home, ".local", "share")
	}
	cfg := os.Getenv("XDG_CONFIG_HOME")
	if cfg == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, fmt.Errorf("locating home directory: %w", err)
		}
		cfg = filepath.Join(home, ".config")
	}

	scripts, err := findScripts(data)
	if err != nil {
		return nil, err
	}

	return &Paths{
		Bank:    filepath.Join(data, "auricle", "hrir"),
		Conf:    filepath.Join(cfg, "auricle", "spatial.conf"),
		Scripts: scripts,
	}, nil
}

// findScripts locates the generator scripts across install layouts.
func findScripts(dataHome string) (string, error) {
	var candidates []string
	if env := os.Getenv("AURICLE_SCRIPTS"); env != "" {
		candidates = append(candidates, env)
	}
	// Alongside the running binary, for a relocatable install.
	if exe, err := os.Executable(); err == nil {
		candidates = append(candidates,
			filepath.Join(filepath.Dir(exe), "..", "share", "auricle", "scripts"))
	}
	candidates = append(candidates,
		filepath.Join(dataHome, "auricle", "scripts"),
		"/usr/share/auricle/scripts",
		"/usr/local/share/auricle/scripts",
	)
	// Running from a source tree or a test working directory: walk up looking
	// for the scripts rather than assuming the process started at the root.
	if cwd, err := os.Getwd(); err == nil {
		for dir := cwd; ; {
			candidates = append(candidates, filepath.Join(dir, "scripts"))
			parent := filepath.Dir(dir)
			if parent == dir {
				break
			}
			dir = parent
		}
	}

	for _, dir := range candidates {
		if _, err := os.Stat(filepath.Join(dir, "build-hrir-bank.py")); err == nil {
			abs, err := filepath.Abs(dir)
			if err != nil {
				return dir, nil
			}
			return abs, nil
		}
	}
	return "", &Missing{
		What: "the spatial audio generator scripts are not installed",
		Fix:  "reinstall Auricle, or set AURICLE_SCRIPTS to the scripts directory",
	}
}

// CheckPrerequisites reports whether the renderer could be provisioned,
// without changing anything. The UI uses this to explain why the feature is
// unavailable instead of offering a switch that cannot work.
func CheckPrerequisites() error {
	if _, err := exec.LookPath("pw-cli"); err != nil {
		return &Missing{
			What: "PipeWire command-line tools are missing",
			Fix: "install " + packageHint("pipewire-bin", "pipewire-utils",
				"pipewire"),
		}
	}
	if _, err := exec.LookPath("pipewire"); err != nil {
		return &Missing{
			What: "PipeWire is not installed",
			Fix:  "install pipewire",
		}
	}
	if _, err := exec.LookPath("python3"); err != nil {
		return &Missing{
			What: "python3 is required to generate the spatial audio filters",
			Fix:  "install python3",
		}
	}
	if len(Profiles()) == 0 {
		return &Missing{
			What: "no head-related transfer function data found",
			Fix: "install " + packageHint("libmysofa1", "libmysofa", "libmysofa") +
				", or set AURICLE_SOFA to a .sofa file",
		}
	}
	return nil
}

// findSOFA locates a head-related transfer function dataset.
func findSOFA() string {
	// An explicit override wins, so a user with a dataset of their own -- or a
	// distribution we have not anticipated -- is never stuck.
	if env := os.Getenv("AURICLE_SOFA"); env != "" {
		if _, err := os.Stat(env); err == nil {
			return env
		}
	}
	for _, dir := range sofaDirs {
		if p := filepath.Join(dir, preferredSofa); fileExists(p) {
			return p
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		names := make([]string, 0, len(entries))
		for _, e := range entries {
			if strings.EqualFold(filepath.Ext(e.Name()), ".sofa") {
				names = append(names, e.Name())
			}
		}
		if len(names) > 0 {
			// Deterministic choice: the same machine must not silently switch
			// datasets between runs, which would change how audio sounds.
			sort.Strings(names)
			return filepath.Join(dir, names[0])
		}
	}
	return ""
}

func fileExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}

// packageHint names the package providing something, for the distribution in
// use. Naming a Debian package on Fedora is worse than saying nothing: it
// sends the user looking for something that does not exist.
func packageHint(debian, fedora, arch string) string {
	ids := distroIDs()
	for _, id := range ids {
		switch id {
		case "debian", "ubuntu", "linuxmint", "pop", "elementary":
			return debian
		case "fedora", "rhel", "centos":
			return fedora
		case "arch", "archlinux", "manjaro", "endeavouros":
			return arch
		}
	}
	// Unknown distribution: give every name rather than guess wrong.
	return fmt.Sprintf("%s (Debian/Ubuntu), %s (Fedora), %s (Arch)",
		debian, fedora, arch)
}

// distroIDs returns ID followed by ID_LIKE entries from os-release.
func distroIDs() []string {
	data, err := os.ReadFile(osRelease)
	if err != nil {
		return nil
	}
	var ids []string
	var like []string
	for line := range strings.SplitSeq(string(data), "\n") {
		key, value, ok := strings.Cut(strings.TrimSpace(line), "=")
		if !ok {
			continue
		}
		value = strings.Trim(value, `"'`)
		switch key {
		case "ID":
			ids = append(ids, strings.ToLower(value))
		case "ID_LIKE":
			like = append(like, strings.Fields(strings.ToLower(value))...)
		}
	}
	return append(ids, like...)
}

// Profiles lists only known SOFA files. An IPC argument never becomes a
// filesystem path. Allow a personal collection alongside the system datasets.
func Profiles() map[string]string {
	out := make(map[string]string)
	if def := findSOFA(); def != "" {
		out["default"] = def
	}
	dirs := append([]string{}, sofaDirs...)
	data := os.Getenv("XDG_DATA_HOME")
	if data == "" {
		if home, err := os.UserHomeDir(); err == nil {
			data = filepath.Join(home, ".local", "share")
		}
	}
	if data != "" {
		dirs = append(dirs, filepath.Join(data, "auricle", "sofa"))
	}
	for _, dir := range dirs {
		entries, _ := os.ReadDir(dir)
		for _, entry := range entries {
			name := entry.Name()
			if name != preferredSofa && strings.EqualFold(filepath.Ext(name), ".sofa") {
				path := filepath.Join(dir, name)
				if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
					out[name] = path
					if out["default"] == "" {
						out["default"] = path
					}
				}
			}
		}
	}
	return out
}

// Provision prepares a validated default bank and stereo graph.
func Provision(ctx context.Context, p *Paths) error {
	return provision(ctx, p, "default", "stereo", "", false)
}

func provision(ctx context.Context, p *Paths, profile, layout, output string, eq bool) error {
	if err := CheckPrerequisites(); err != nil {
		return err
	}
	sofa := Profiles()[profile]
	if sofa == "" {
		return fmt.Errorf("unknown HRTF profile %q", profile)
	}

	// Invalidate caches when the dataset, builder or topology changes.
	// Include the absolute path since it is embedded in the graph config.
	hash := sha256.New()
	if p.baseBank == "" {
		p.baseBank, p.baseConf = p.Bank, p.Conf
	}
	fmt.Fprintf(hash, "%q %q %q", p.baseBank, layout, output)
	for _, path := range []string{sofa, filepath.Join(p.Scripts, "build-hrir-bank.py"), filepath.Join(p.Scripts, "build-graph.py")} {
		info, err := os.Stat(path)
		if err != nil {
			return err
		}
		fmt.Fprintf(hash, "%q %d %d", path, info.ModTime().UnixNano(), info.Size())
	}
	key := fmt.Sprintf("%x", hash.Sum(nil)[:12])
	p.Bank = filepath.Join(p.baseBank, key)
	args := []string{"--bank", p.Bank, "--layout", layout, "--target", output}
	if eq {
		key += "-eq"
		args = append(args, "--eq")
	}
	p.Conf = strings.TrimSuffix(p.baseConf, ".conf") + "-" + key + ".conf"
	if !bankComplete(p.Bank) || !fileExists(filepath.Join(p.Bank, "verified")) {
		if err := os.MkdirAll(filepath.Dir(p.Bank), 0o700); err != nil {
			return err
		}
		temp, err := os.MkdirTemp(filepath.Dir(p.Bank), ".building-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(temp)
		if err := runScript(ctx, p.Scripts, "build-hrir-bank.py", "--sofa", sofa, "--out", temp); err != nil {
			return fmt.Errorf("generating impulse response bank: %w", err)
		}
		if !bankComplete(temp) {
			return errors.New("generator produced an incomplete bank")
		}
		if err := os.WriteFile(filepath.Join(temp, "verified"), []byte(key), 0o600); err != nil {
			return err
		}
		if err := os.Rename(temp, p.Bank); err != nil {
			// A broken bank may contain user files. Leave it intact.
			return fmt.Errorf("cannot install filters at %s: %w", p.Bank, err)
		}
	}
	if stale, err := confStale(p.Conf, p.Bank); err != nil {
		return err
	} else if stale {
		if err := runScript(ctx, p.Scripts, "build-graph.py", append(args, "--out", p.Conf)...); err != nil {
			return fmt.Errorf("generating filter graph: %w", err)
		}
	}
	return nil
}

// bankComplete reports whether the bank holds a plausible set of responses.
// It checks for a uniformly spaced set rather than merely a non-empty
// directory, so a half-written bank from an interrupted run is regenerated.
func bankComplete(dir string) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	var found []int
	for _, e := range entries {
		name := strings.TrimSuffix(e.Name(), ".wav")
		if name == e.Name() {
			continue
		}
		if az, err := strconv.Atoi(name); err == nil {
			found = append(found, az)
		}
	}
	if len(found) < 4 || 360%len(found) != 0 {
		return false
	}
	step := 360 / len(found)
	seen := make(map[int]bool, len(found))
	for _, az := range found {
		seen[az] = true
	}
	for i := range len(found) {
		if !seen[i*step] {
			return false
		}
	}
	return true
}

func confStale(conf, bank string) (bool, error) {
	ci, err := os.Stat(conf)
	if errors.Is(err, os.ErrNotExist) {
		return true, nil
	}
	if err != nil {
		return false, fmt.Errorf("checking %s: %w", conf, err)
	}
	bi, err := os.Stat(bank)
	if err != nil {
		return true, nil
	}
	return ci.ModTime().Before(bi.ModTime()), nil
}

func runScript(ctx context.Context, dir, name string, args ...string) error {
	// Generating 24 responses takes a few seconds; the ceiling is generous so
	// a slow machine is not mistaken for a hung one.
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()

	full := append([]string{filepath.Join(dir, name)}, args...)
	cmd := exec.CommandContext(ctx, "python3", full...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if len(msg) > 500 {
			msg = msg[len(msg)-500:]
		}
		if ctx.Err() != nil {
			return fmt.Errorf("%s timed out: %s", name, msg)
		}
		return fmt.Errorf("%s failed: %v: %s", name, err, msg)
	}
	return nil
}

// Runner supervises the PipeWire process hosting the filter graph.
//
// The graph runs as a child of the daemon rather than a systemd unit of its
// own, for two reasons: enabling and disabling the feature becomes immediate
// rather than a unit round trip, and the virtual sink only exists while the
// feature is on -- a permanently present duplicate output device would be a
// confusing thing to leave in the user's sound settings.
type Runner struct {
	mu   sync.Mutex
	conf string
	cmd  *exec.Cmd
	done chan struct{}
}

// NewRunner returns a runner for a generated config.
func NewRunner(conf string) *Runner { return &Runner{conf: conf} }

// Start launches the graph and waits for its sink to appear.
func (r *Runner) Start(ctx context.Context) (*Graph, error) {
	r.mu.Lock()
	if r.cmd != nil {
		r.mu.Unlock()
		return FindGraph()
	}

	if _, err := os.Stat(r.conf); err != nil {
		r.mu.Unlock()
		return nil, fmt.Errorf("filter graph config missing: %w", err)
	}

	cmd := exec.Command("pipewire", "-c", r.conf)
	cmd.Stdout = nil
	cmd.Stderr = nil
	if err := cmd.Start(); err != nil {
		r.mu.Unlock()
		return nil, fmt.Errorf("starting filter graph: %w", err)
	}
	r.cmd = cmd
	r.done = make(chan struct{})
	go func(c *exec.Cmd, done chan struct{}) {
		_ = c.Wait()
		close(done)
	}(cmd, r.done)
	r.mu.Unlock()

	// The graph takes a moment to register its nodes. Poll rather than sleep
	// a fixed interval so a fast machine is not penalised and a slow one is
	// not cut off.
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if g, err := FindGraph(); err == nil {
			return g, nil
		}
		select {
		case <-ctx.Done():
			_ = r.Stop()
			return nil, ctx.Err()
		case <-r.done:
			_ = r.Stop()
			return nil, errors.New("filter graph exited during startup")
		case <-time.After(200 * time.Millisecond):
		}
	}
	_ = r.Stop()
	return nil, errors.New("filter graph did not register its sink in time")
}

// Running reports whether the graph process is alive.
func (r *Runner) Running() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.cmd == nil {
		return false
	}
	select {
	case <-r.done:
		return false
	default:
		return true
	}
}

// Stop terminates the graph.
func (r *Runner) Stop() error {
	r.mu.Lock()
	cmd, done := r.cmd, r.done
	r.cmd, r.done = nil, nil
	r.mu.Unlock()

	if cmd == nil || cmd.Process == nil {
		return nil
	}

	// SIGTERM lets PipeWire remove its nodes cleanly, so applications see the
	// sink disappear rather than a dead endpoint.
	_ = cmd.Process.Signal(os.Interrupt)
	select {
	case <-done:
		return nil
	case <-time.After(3 * time.Second):
		_ = cmd.Process.Kill()
		<-done
		return nil
	}
}
