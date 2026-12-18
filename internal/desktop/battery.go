package desktop

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/AlexAli29/auricle/internal/ipc"
)

const (
	minute     = int64(time.Minute / time.Millisecond)
	maxAge     = 7 * 24 * 60 * minute
	maxSamples = 256
	maxDevices = 8
)

type sample struct {
	time     int64
	level    int
	charging bool
}

func (s sample) MarshalJSON() ([]byte, error) {
	return json.Marshal([3]any{s.time, s.level, s.charging})
}

func (s *sample) UnmarshalJSON(raw []byte) error {
	var fields []any
	if err := json.Unmarshal(raw, &fields); err != nil {
		return err
	}
	if len(fields) == 3 {
		ts, t := fields[0].(float64)
		level, n := fields[1].(float64)
		charging, b := fields[2].(bool)
		if t && n && b && ts == float64(int64(ts)) && level >= 0 && level <= 100 && float64(int(level)) == level {
			*s = sample{int64(ts), int(level), charging}
			return nil
		}
	}
	return errors.New("invalid battery sample")
}

type batteryRecord struct {
	Left      []sample       `json:"left"`
	Right     []sample       `json:"right"`
	Case      []sample       `json:"case"`
	Remaining map[string]int `json:"remaining_minutes"`
}

type batteryHistory map[string]*batteryRecord

// Estimate only from a sustained, uninterrupted discharge. Allow one
// percentage point for quantization and round down to whole minutes.
func remaining(rows []sample, since, now int64) (int, bool) {
	if len(rows) < 4 || since == 0 {
		return 0, false
	}
	last := rows[len(rows)-1]
	if last.charging || last.time < now-15*minute || last.time > now || last.time < since {
		return 0, false
	}
	for i := len(rows) - 2; i >= 0; i-- {
		older, newer := rows[i], rows[i+1]
		if older.charging || older.time < since || newer.time <= older.time ||
			newer.time-older.time > 15*minute || older.level <= newer.level || last.time-older.time > 60*minute {
			break
		}
		span, drop := last.time-older.time, older.level-last.level
		if len(rows)-i >= 4 && span >= 15*minute && drop >= 3 {
			minutes := int(int64(last.level) * span / (int64(drop+1) * minute))
			return minutes, minutes <= 24*60
		}
	}
	return 0, false
}

type reading struct {
	value ipc.ComponentBattery
	since int64
}

type batteryUpdate struct {
	devices snapshot
	now     int64
}

type readings map[string][3]reading

// Ignore unrelated snapshots, including volume, mode and sensor settings.
func batteryChanged(prev, next snapshot) bool {
	if (prev == nil) != (next == nil) || len(prev) != len(next) {
		return true
	}
	for addr, d := range next {
		old, ok := prev[addr]
		if !ok || old.AAPConnected != d.AAPConnected || old.Battery != d.Battery {
			return true
		}
	}
	return false
}

// The initial daemon snapshot is a baseline, not a timestamped report.
// Observations after a gap must form a new discharge interval.
func (history batteryHistory) update(previous readings, event batteryUpdate) readings {
	current := readings{}
	for addr, d := range event.devices {
		if !d.Paired || !d.Connected || !d.AAPConnected {
			continue
		}
		if history[addr] == nil {
			history[addr] = &batteryRecord{}
		}
		record := history[addr]
		var next [3]reading
		for i, b := range []ipc.ComponentBattery{d.Battery.Left, d.Battery.Right, d.Battery.Case} {
			// ComponentHeadset occupies the legacy left and right IPC slots.
			if i > 0 && d.ModelKind == "airpods_max" {
				break
			}
			if !b.Present || b.Level < 0 || b.Level > 100 {
				continue
			}
			old := previous[addr][i]
			next[i] = reading{b, old.since}
			if previous == nil || b == old.value {
				continue
			}
			if !old.value.Present || old.since == 0 || b.Charging || b.Level > old.value.Level {
				next[i].since = event.now
			}
			rows := record.parts()[i]
			*rows = append(*rows, sample{event.now, b.Level, b.Charging})
		}
		current[addr] = next
	}
	latest := map[string]int64{}
	for addr, record := range history {
		if record == nil {
			delete(history, addr)
			continue
		}
		record.Remaining = map[string]int{}
		for i, list := range record.parts() {
			rows := slices.DeleteFunc(*list, func(s sample) bool { return s.time < event.now-maxAge || s.time > event.now })
			rows = rows[max(0, len(rows)-maxSamples):]
			if rows == nil {
				rows = []sample{}
			}
			*list = rows
			if len(rows) == 0 {
				continue
			}
			latest[addr] = max(latest[addr], rows[len(rows)-1].time)
			if n, ok := remaining(rows, current[addr][i].since, event.now); ok {
				record.Remaining[[3]string{"left", "right", "case"}[i]] = n
			}
		}
		if latest[addr] == 0 {
			delete(history, addr)
		}
	}
	for len(history) > maxDevices {
		oldest := ""
		for addr := range history {
			if oldest == "" || latest[addr] < latest[oldest] {
				oldest = addr
			}
		}
		delete(history, oldest)
	}
	if event.devices == nil {
		return nil
	}
	return current
}

func (r *batteryRecord) parts() [3]*[]sample { return [3]*[]sample{&r.Left, &r.Right, &r.Case} }

func (previous readings) save(event batteryUpdate) (readings, error) {
	prefs, err := readPreferences()
	if err != nil || !prefs.BatteryHistory {
		return nil, err
	}
	dir, err := dataDirectory()
	if err != nil {
		return nil, err
	}
	file := filepath.Join(dir, "battery.json")
	history := batteryHistory{}
	var old []byte
	f, err := os.Open(file)
	if err == nil {
		old, err = io.ReadAll(io.LimitReader(f, 1<<20))
		f.Close()
		if err != nil {
			return nil, err
		}
		if err = json.Unmarshal(old, &history); err != nil {
			return nil, err
		}
		if history == nil {
			return nil, errors.New("invalid battery history")
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	current := history.update(previous, event)
	if len(history) == 0 && len(old) == 0 {
		return current, nil
	}
	raw, err := json.Marshal(history)
	if err != nil || bytes.Equal(old, raw) {
		return current, err
	}
	tmp, err := os.CreateTemp(dir, ".battery-*")
	if err != nil {
		return nil, err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(raw)
	if err = errors.Join(err, tmp.Close()); err != nil {
		return nil, err
	}
	if err = os.Rename(tmp.Name(), file); err != nil {
		return nil, err
	}
	return current, nil
}

func watchBatteries(ctx context.Context, updates <-chan batteryUpdate) {
	var previous readings
	for {
		select {
		case <-ctx.Done():
			return
		case event := <-updates:
			var err error
			previous, err = previous.save(event)
			if err != nil {
				slog.Warn("battery history unavailable", "err", err)
			}
		}
	}
}
