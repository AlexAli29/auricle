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

func TestAdapterPower(t *testing.T) {
	m := &Manager{adapters: make(map[dbus.ObjectPath]bool), events: make(chan Event, 8)}
	update := func(path dbus.ObjectPath, on bool) {
		m.handleSignal(&dbus.Signal{Name: propsInterface + ".PropertiesChanged", Path: path, Body: []any{adapterInterface, map[string]dbus.Variant{"Powered": dbus.MakeVariant(on)}}})
	}
	if m.Powered() != nil {
		t.Fatal("missing adapter is not powered off")
	}
	update("/a", false)
	update("/a", false)
	if len(m.events) != 1 || (<-m.events).Kind != AdapterChanged || *m.Powered() {
		t.Fatal("power event")
	}
	update("/b", true)
	if !*m.Powered() {
		t.Fatal("second adapter")
	}
	m.adapter("/b", nil)
	if *m.Powered() {
		t.Fatal("stale adapter")
	}
	m.adapter("/a", nil)
	if m.Powered() != nil {
		t.Fatal("stale power")
	}
}
