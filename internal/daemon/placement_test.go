package daemon

import (
	"log/slog"
	"testing"
	"time"

	"github.com/AlexAli29/auricle/internal/airpods/aap"
	"github.com/AlexAli29/auricle/internal/ble"
	"github.com/AlexAli29/auricle/internal/bluetooth"
	"github.com/AlexAli29/auricle/internal/ipc"
	"github.com/AlexAli29/auricle/internal/spatial"
)

func TestNearbyCaseCannotSupplyBattery(t *testing.T) {
	rt := &deviceRuntime{bt: bluetooth.Device{Connected: true, Paired: true, Modalias: "bluetooth:v004Cp2027d0001"}, adSources: make(map[string]time.Time), battery: unknownBattery()}
	rt.battery.Left = ipc.ComponentBattery{Present: true, Level: 100}
	d := &Daemon{server: ipc.NewServer(slog.Default(), nil), batteries: &batteryStore{entries: make(map[string]persistedBattery)}, spatial: spatial.NewController(slog.Default()), devices: map[string]*deviceRuntime{"a": rt}}
	d.applyAdvertisement(ble.Advertisement{Source: "other", Model: 0x2027, PodHigh: 100, PodLow: 100, Case: 80})
	if d.fullState().Devices[0].Battery.Case.Level != -1 {
		t.Fatal("nearby case surfaced as ours")
	}
}

func TestPlacement(t *testing.T) {
	const unknown = "unknown"
	for _, tc := range []struct{ primary, secondary, side, charging, left, right, worn, stowed string }{
		{"in_ear", "out_of_ear", "right", "", "out_of_ear", "in_ear", "", ""},
		{"in_ear", "in_case", "left", "", "in_ear", "in_case", "left", "right"},
		{"in_case", "out_of_ear", "right", "", "out_of_ear", "in_case", "left", "right"},
		{"in_ear", "disconnected", "right", "", "disconnected", "in_ear", "", ""},
		{"in_ear", "in_ear", "", "", "in_ear", "in_ear", "", ""},
		{"out_of_ear", "in_ear", "", "", unknown, unknown, "", ""},
		{"disconnected", "in_ear", "", "", unknown, unknown, "", ""},
		{"in_case", "in_ear", "", "right", "in_ear", "in_case", "left", "right"},
		{"in_case", "in_ear", "", "", unknown, unknown, "", ""},
	} {
		rt := deviceRuntime{ear: ipc.EarState{Primary: tc.primary, Secondary: tc.secondary}, primarySide: tc.side, chargingSide: tc.charging}
		ear, worn, stowed := rt.placement()
		if ear.Left != tc.left || ear.Right != tc.right || worn != tc.worn || stowed != tc.stowed {
			t.Errorf("%+v: got %+v %s %s", tc, ear, worn, stowed)
		}
	}
}

func TestChargingSideRequiresCurrentPair(t *testing.T) {
	left := aap.BatteryReading{Component: aap.ComponentLeft, Level: 10, State: aap.ChargeStateCharging}
	right := aap.BatteryReading{Component: aap.ComponentRight, Level: 60, State: aap.ChargeStateDischarging}
	if chargingSide([]aap.BatteryReading{left}) != "" {
		t.Error("one reading cannot determine a side")
	}
	if chargingSide([]aap.BatteryReading{left, right}) != "left" {
		t.Error("expected left")
	}
	right.State = aap.ChargeStateCharging
	if chargingSide([]aap.BatteryReading{left, right}) != "" {
		t.Error("ambiguous charging")
	}
}
