// Package settings persists user preferences as JSON under XDG_CONFIG_HOME
// and notifies the daemon when they change.
package settings

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"github.com/AlexAli29/auricle/internal/branding"
)

// Settings holds every user-tunable preference. JSON tags are the wire names
// used both on disk and over IPC (docs/IPC.md).
type Settings struct {
	AutoConnect         bool `json:"auto_connect"`
	AutoPause           bool `json:"auto_pause"`
	AutoResume          bool `json:"auto_resume"`
	PauseOnSingleEar    bool `json:"pause_on_single_ear"`
	NotifyConnect       bool `json:"notify_connect"`
	NotifyLowBattery    bool `json:"notify_low_battery"`
	LowBatteryThreshold int  `json:"low_battery_threshold"`
	TrayEnabled         bool `json:"tray_enabled"`
	// FastUpdates enables LE advertisement scanning: refresh hints for
	// nearby lid and wear changes, without trusting advertised battery. Costs
	// a continuous scan session on the adapter.
	FastUpdates bool `json:"fast_updates"`
}

// Defaults returns the out-of-the-box configuration.
func Defaults() Settings {
	return Settings{
		AutoPause:           true,
		AutoResume:          true,
		PauseOnSingleEar:    true,
		NotifyConnect:       true,
		NotifyLowBattery:    true,
		LowBatteryThreshold: 20,
		TrayEnabled:         true,
		FastUpdates:         true,
	}
}

func (s *Settings) normalize() {
	if s.LowBatteryThreshold < 5 {
		s.LowBatteryThreshold = 5
	}
	if s.LowBatteryThreshold > 50 {
		s.LowBatteryThreshold = 50
	}
}

// Store is a concurrency-safe settings holder backed by a JSON file.
type Store struct {
	mu       sync.Mutex
	path     string
	current  Settings
	onChange func(Settings)
	// notifyMu keeps change callbacks in commit order without holding the
	// store lock during delivery.
	notifyMu sync.Mutex
}

// NewStore loads settings from the default XDG path, creating defaults if the
// file does not exist. A missing or corrupt file is not fatal: defaults are
// used and the next Save rewrites it.
func NewStore() (*Store, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return nil, fmt.Errorf("resolving config dir: %w", err)
	}
	st := &Store{
		path:    filepath.Join(dir, branding.SettingsDir, "settings.json"),
		current: Defaults(),
	}
	raw, err := os.ReadFile(st.path)
	switch {
	case err == nil:
		if jsonErr := json.Unmarshal(raw, &st.current); jsonErr != nil {
			// Corrupt settings should never brick the daemon.
			st.current = Defaults()
		}
	case os.IsNotExist(err):
		// First run.
	default:
		return nil, fmt.Errorf("reading settings: %w", err)
	}
	st.current.normalize()
	return st, nil
}

// OnChange registers a callback invoked (without the lock held) after every
// successful Update.
func (s *Store) OnChange(fn func(Settings)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.onChange = fn
}

// Get returns a copy of the current settings.
func (s *Store) Get() Settings {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.current
}

// Update applies a partial JSON patch (only the keys present are changed),
// persists the result, and returns the updated settings. The in-memory
// state only changes after a successful save, so daemon behavior and the
// on-disk file never disagree; change callbacks are delivered in commit
// order.
func (s *Store) Update(patch json.RawMessage) (Settings, error) {
	// Serialize the whole commit (patch → save → notify) so a concurrent
	// Update cannot deliver its callback out of order.
	s.notifyMu.Lock()
	defer s.notifyMu.Unlock()

	s.mu.Lock()
	next := s.current
	if err := json.Unmarshal(patch, &next); err != nil {
		s.mu.Unlock()
		return s.current, fmt.Errorf("applying settings patch: %w", err)
	}
	next.normalize()
	if err := s.save(next); err != nil {
		current := s.current
		s.mu.Unlock()
		return current, err
	}
	s.current = next
	notify := s.onChange
	s.mu.Unlock()

	if notify != nil {
		notify(next)
	}
	return next, nil
}

func (s *Store) save(value Settings) error {
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return fmt.Errorf("creating settings dir: %w", err)
	}
	raw, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return fmt.Errorf("encoding settings: %w", err)
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return fmt.Errorf("writing settings: %w", err)
	}
	if err := os.Rename(tmp, s.path); err != nil {
		return fmt.Errorf("committing settings: %w", err)
	}
	return nil
}
