package bluetooth

import (
	"testing"

	"github.com/godbus/dbus/v5"
)

func TestOnlyPublishMeaningfulChanges(t *testing.T) {
	const path dbus.ObjectPath = "/dev_test"
	m := &Manager{devices: map[dbus.ObjectPath]Device{path: {Path: path, Paired: true}}, events: make(chan Event, 4)}
	m.applyChange(path, map[string]dbus.Variant{"RSSI": dbus.MakeVariant(int16(-38)), "Paired": dbus.MakeVariant(true)})
	if len(m.events) != 0 {
		t.Fatal("RSSI refresh triggered a state rebuild")
	}
	m.applyChange(path, map[string]dbus.Variant{"Paired": dbus.MakeVariant(false)})
	select {
	case ev := <-m.events:
		if ev.Device.Paired {
			t.Fatal("lost unpairing")
		}
	default:
		t.Fatal("missing unpair event")
	}
}
