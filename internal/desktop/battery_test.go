package desktop

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/AlexAli29/auricle/internal/ipc"
)

func TestBatteryCollectionRequiresExplicitOptIn(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	dir, err := dataDirectory()
	if err != nil {
		t.Fatal(err)
	}
	prefs := filepath.Join(dir, "preferences.json")
	file := filepath.Join(dir, "battery.json")
	var previous readings
	device := ipc.DeviceState{Address: address, Connected: true, Paired: true, AAPConnected: true, Name: "private", HeartRateEnabled: true}
	device.Battery.Left = ipc.ComponentBattery{Level: 1, Present: true}
	device.Battery.Right = ipc.ComponentBattery{Level: 100, Present: false, Charging: true}
	device.Battery.Case = ipc.ComponentBattery{Level: -1, Present: true}
	now := int64(1800000000000)
	save := func() {
		t.Helper()
		previous, err = previous.save(batteryUpdate{snapshot{address: device}, now})
		if err != nil {
			t.Fatal(err)
		}
		now += minute
	}
	save()
	write(t, prefs, `{"battery_history":false}`)
	save()
	write(t, prefs, `{"battery_history":true}`)
	save()
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatal("stored old or unauthorized data")
	}
	expected := fmt.Sprintf(`{"%s":{"left":[[%d,0,false]],"right":[],"case":[],"remaining_minutes":{}}}`, address, now)
	device.Battery.Left.Level = 0
	save()
	save()
	device.AAPConnected = false
	device.Battery.Left.Level = 6
	save()
	device.AAPConnected = true
	device.Paired = false
	save()
	device.Paired = true
	write(t, prefs, `{"battery_history":false}`)
	save()
	raw, err := os.ReadFile(file)
	if err != nil || string(raw) != expected {
		t.Fatalf("history %s, %v", raw, err)
	}
	info, err := os.Stat(file)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("expected 0600, got %v, %v", info, err)
	}
	for _, raw := range []string{`[1,null,false]`, `[1,0,null]`, `[1,101,false]`, `[1,65.5,true]`} {
		if json.Unmarshal([]byte(raw), new(sample)) == nil {
			t.Errorf("bad sample accepted: %s", raw)
		}
	}
}

func TestIndependentDischargeAndRecovery(t *testing.T) {
	h := batteryHistory{}
	previous := readings{}
	now := int64(1800000000000)
	device := ipc.DeviceState{Connected: true, Paired: true, AAPConnected: true}
	for i := 0; i < 4; i++ {
		device.Battery.Left = ipc.ComponentBattery{Present: true, Level: 83 - i}
		device.Battery.Right = ipc.ComponentBattery{Present: true, Level: 70 + i, Charging: true}
		device.Battery.Case = ipc.ComponentBattery{Present: true, Level: 56 - i*2}
		previous = h.update(previous, batteryUpdate{snapshot{address: device}, now + int64(i)*5*minute})
		if i < 3 && len(h[address].Remaining) != 0 {
			t.Fatal("estimate before enough samples")
		}
	}
	estimates := h[address].Remaining
	if len(estimates) != 2 || estimates["left"] != 300 || estimates["case"] != 107 {
		t.Fatalf("estimates %v", estimates)
	}
	device.Battery.Left.Present = false
	device.Battery.Case.Charging = true
	previous = h.update(previous, batteryUpdate{snapshot{address: device}, now + 16*minute})
	if len(h[address].Remaining) != 0 {
		t.Fatal("absent or charging component has ETA")
	}
	device.Battery.Left.Present = true
	device.Battery.Left.Level = 79
	h.update(previous, batteryUpdate{snapshot{address: device}, now + 17*minute})
	if len(h[address].Remaining) != 0 {
		t.Fatal("discharge bridged a gap")
	}
	rows := h[address].Left[:4]
	if _, ok := remaining(rows, now, now+31*minute); ok {
		t.Fatal("stale ETA")
	}
	if _, ok := remaining(rows, now+1, now+16*minute); ok {
		t.Fatal("used a previous session")
	}
	rows[2].level = 90
	if _, ok := remaining(rows, now, now+16*minute); ok {
		t.Fatal("rising level in discharge")
	}
}

func TestBoundedBatteryHistory(t *testing.T) {
	now := int64(1800000000000)
	history := batteryHistory{}
	for i := range maxDevices + 1 {
		rec := &batteryRecord{}
		for j := range maxSamples + 100 {
			rec.Left = append(rec.Left, sample{now - int64(maxSamples+100-j)*minute + int64(i), j % 101, false})
		}
		rec.Right = []sample{{now - maxAge - 1, 0, false}, {now + minute, 4, true}}
		history[fmt.Sprintf("A1:B2:C3:D4:E5:%02X", i)] = rec
	}
	history.update(nil, batteryUpdate{snapshot{}, now})
	if len(history) != maxDevices || history["A1:B2:C3:D4:E5:00"] != nil {
		t.Fatal("did not evict oldest device")
	}
	for _, d := range history {
		if len(d.Left) != maxSamples || len(d.Right) != 0 {
			t.Fatal("incorrect retention")
		}
	}
}
