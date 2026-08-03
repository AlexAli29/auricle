package daemon

import (
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"github.com/AlexAli29/auricle/internal/branding"
	"github.com/AlexAli29/auricle/internal/ipc"
)

// persistedBattery is the last battery reading remembered for one device.
//
// A closed case reports nothing — not over the accessory protocol and not
// in its broadcasts — so without a remembered value the app would show a
// dash after every restart or reboot until the case is next opened. Keeping
// the last reading on disk is what makes the levels feel continuous.
type persistedBattery struct {
	Left    ipc.ComponentBattery `json:"left"`
	Right   ipc.ComponentBattery `json:"right"`
	Case    ipc.ComponentBattery `json:"case"`
	SavedAt time.Time            `json:"saved_at"`
}

// persistMaxAge discards readings too old to be meaningful.
const persistMaxAge = 30 * 24 * time.Hour

// batteryStore persists last-known levels between runs.
type batteryStore struct {
	log  *slog.Logger
	path string

	mu      sync.Mutex
	entries map[string]persistedBattery
	dirty   bool
}

func statePath() string {
	dir := os.Getenv("XDG_STATE_HOME")
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return filepath.Join(os.TempDir(),
				"auricle-"+strconv.Itoa(os.Getuid())+"-battery.json")
		}
		dir = filepath.Join(home, ".local", "state")
	}
	return filepath.Join(dir, branding.SettingsDir, "battery.json")
}

// newBatteryStore loads remembered levels; a missing or unreadable file
// simply means nothing is remembered yet.
func newBatteryStore(log *slog.Logger) *batteryStore {
	s := &batteryStore{
		log:     log,
		path:    statePath(),
		entries: make(map[string]persistedBattery),
	}
	raw, err := os.ReadFile(s.path)
	if err != nil {
		return s
	}
	var loaded map[string]persistedBattery
	if err := json.Unmarshal(raw, &loaded); err != nil {
		log.Debug("ignoring unreadable battery state", "err", err)
		return s
	}
	for key, entry := range loaded {
		if time.Since(entry.SavedAt) < persistMaxAge {
			s.entries[key] = entry
		}
	}
	return s
}

// restore returns the remembered levels for a device, marked not-live so
// the UI shows them as last known rather than current.
func (s *batteryStore) restore(key string) (ipc.BatteryState, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.entries[key]
	if !ok {
		return ipc.BatteryState{}, false
	}
	stale := func(c ipc.ComponentBattery) ipc.ComponentBattery {
		c.Present = false
		return c
	}
	return ipc.BatteryState{
		Left:  stale(entry.Left),
		Right: stale(entry.Right),
		Case:  stale(entry.Case),
	}, true
}

// remember records the latest reading for a device.
func (s *batteryStore) remember(key string, b ipc.BatteryState) {
	s.mu.Lock()
	defer s.mu.Unlock()
	prev, ok := s.entries[key]
	if ok && prev.Left == b.Left && prev.Right == b.Right && prev.Case == b.Case {
		return
	}
	s.entries[key] = persistedBattery{
		Left: b.Left, Right: b.Right, Case: b.Case, SavedAt: time.Now(),
	}
	s.dirty = true
}

// flush writes pending changes; it is cheap to call often.
func (s *batteryStore) flush() {
	s.mu.Lock()
	if !s.dirty {
		s.mu.Unlock()
		return
	}
	raw, err := json.Marshal(s.entries)
	s.dirty = false
	s.mu.Unlock()
	if err != nil {
		return
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		s.log.Debug("cannot create state dir", "err", err)
		return
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		s.log.Debug("cannot write battery state", "err", err)
		return
	}
	if err := os.Rename(tmp, s.path); err != nil {
		s.log.Debug("cannot commit battery state", "err", err)
	}
}
