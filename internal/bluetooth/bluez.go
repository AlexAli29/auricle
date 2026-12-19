// Package bluetooth wraps the BlueZ D-Bus API (org.bluez) with a typed,
// event-driven view of paired devices. It is deliberately Apple-agnostic:
// model recognition lives in internal/airpods.
package bluetooth

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"
)

const (
	bluezBus         = "org.bluez"
	deviceInterface  = "org.bluez.Device1"
	adapterInterface = "org.bluez.Adapter1"
	propsInterface   = "org.freedesktop.DBus.Properties"
)

// Device is a snapshot of a BlueZ device's properties.
type Device struct {
	Path      dbus.ObjectPath
	Address   string
	Name      string
	Alias     string
	Modalias  string
	Icon      string
	Paired    bool
	Connected bool
}

// EventKind classifies device events.
type EventKind int

const (
	// DeviceUpdated covers both a newly seen device and any property change.
	DeviceUpdated EventKind = iota
	// DeviceRemoved means the device object disappeared from BlueZ.
	DeviceRemoved
	AdapterChanged
)

// Event is a device change notification.
type Event struct {
	Kind   EventKind
	Device Device
}

// Manager maintains a live mirror of BlueZ device objects.
type Manager struct {
	conn   *dbus.Conn
	log    *slog.Logger
	events chan Event

	mu       sync.Mutex
	devices  map[dbus.ObjectPath]Device
	adapters map[dbus.ObjectPath]bool
}

// NewManager connects to the system bus and primes the device mirror.
func NewManager(log *slog.Logger) (*Manager, error) {
	conn, err := dbus.ConnectSystemBus()
	if err != nil {
		return nil, fmt.Errorf("connecting to system bus: %w", err)
	}
	m := &Manager{
		conn:     conn,
		log:      log,
		events:   make(chan Event, 128),
		devices:  make(map[dbus.ObjectPath]Device),
		adapters: make(map[dbus.ObjectPath]bool),
	}
	return m, nil
}

// Events returns the device event stream. Events may be dropped if the
// consumer stalls; consumers must treat events as change hints and rely on
// Devices() for authoritative state.
func (m *Manager) Events() <-chan Event { return m.events }

// Close releases the bus connection.
func (m *Manager) Close() error { return m.conn.Close() }

// Run subscribes to BlueZ signals, loads the initial object tree, and pumps
// events until ctx is cancelled.
func (m *Manager) Run(ctx context.Context) error {
	if err := m.conn.AddMatchSignal(
		dbus.WithMatchSender(bluezBus),
		dbus.WithMatchInterface("org.freedesktop.DBus.ObjectManager"),
		dbus.WithMatchMember("InterfacesAdded"),
	); err != nil {
		return fmt.Errorf("subscribing to InterfacesAdded: %w", err)
	}
	if err := m.conn.AddMatchSignal(
		dbus.WithMatchSender(bluezBus),
		dbus.WithMatchInterface("org.freedesktop.DBus.ObjectManager"),
		dbus.WithMatchMember("InterfacesRemoved"),
	); err != nil {
		return fmt.Errorf("subscribing to InterfacesRemoved: %w", err)
	}
	if err := m.conn.AddMatchSignal(
		dbus.WithMatchSender(bluezBus),
		dbus.WithMatchInterface(propsInterface),
		dbus.WithMatchMember("PropertiesChanged"),
		dbus.WithMatchArg(0, deviceInterface),
	); err != nil {
		return fmt.Errorf("subscribing to PropertiesChanged: %w", err)
	}
	if err := m.conn.AddMatchSignal(
		dbus.WithMatchSender(bluezBus),
		dbus.WithMatchInterface(propsInterface),
		dbus.WithMatchMember("PropertiesChanged"),
		dbus.WithMatchArg(0, adapterInterface),
	); err != nil {
		return fmt.Errorf("subscribing to adapter power: %w", err)
	}

	if err := m.conn.AddMatchSignal(
		dbus.WithMatchSender("org.freedesktop.DBus"),
		dbus.WithMatchInterface("org.freedesktop.DBus"),
		dbus.WithMatchMember("NameOwnerChanged"),
		dbus.WithMatchArg(0, bluezBus),
	); err != nil {
		return fmt.Errorf("subscribing to BlueZ lifecycle: %w", err)
	}
	signals := make(chan *dbus.Signal, 64)
	m.conn.Signal(signals)
	defer m.conn.RemoveSignal(signals)
	var retry <-chan time.Time
	load := func() {
		timeout, cancel := context.WithTimeout(ctx, 8*time.Second)
		defer cancel()
		retry = nil
		if err := m.loadManagedObjects(timeout); err != nil && ctx.Err() == nil {
			m.log.Warn("BlueZ unavailable, retrying", "err", err)
			retry = time.After(10 * time.Second)
		}
	}
	load()

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-retry:
			load()
		case sig, ok := <-signals:
			if !ok {
				return fmt.Errorf("system bus signal stream closed")
			}
			if sig.Name == "org.freedesktop.DBus.NameOwnerChanged" && len(sig.Body) == 3 && sig.Body[0] == bluezBus {
				// A departing owner does not emit InterfacesRemoved for
				// every device. Do not trust its stale pairing records.
				m.mu.Lock()
				clear(m.adapters)
				m.mu.Unlock()
				m.emit(Event{Kind: AdapterChanged})
				for _, dev := range m.Devices() {
					m.remove(dev.Path)
				}
				retry = nil
				if sig.Body[2] != "" {
					load()
				}
				continue
			}
			m.handleSignal(sig)
		}
	}
}

// Devices returns a snapshot of all known devices.
func (m *Manager) Devices() []Device {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]Device, 0, len(m.devices))
	for _, d := range m.devices {
		out = append(out, d)
	}
	return out
}

// DeviceByAddress finds a device by its Bluetooth address.
func (m *Manager) DeviceByAddress(address string) (Device, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, d := range m.devices {
		if strings.EqualFold(d.Address, address) {
			return d, true
		}
	}
	return Device{}, false
}

// Connect asks BlueZ to establish a classic connection to the device.
func (m *Manager) Connect(ctx context.Context, address string) error {
	return m.callDevice(ctx, address, "Connect")
}

// Disconnect drops the classic connection.
func (m *Manager) Disconnect(ctx context.Context, address string) error {
	return m.callDevice(ctx, address, "Disconnect")
}

// Powered is unknown until BlueZ reports at least one adapter.
func (m *Manager) Powered() *bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.adapters) == 0 {
		return nil
	}
	on := false
	for _, powered := range m.adapters {
		on = on || powered
	}
	return &on
}

func (m *Manager) adapter(path dbus.ObjectPath, props map[string]dbus.Variant) {
	power, valid := props["Powered"].Value().(bool)
	if props != nil && !valid {
		return
	}
	m.mu.Lock()
	old, known := m.adapters[path]
	if valid {
		m.adapters[path] = power
	} else {
		delete(m.adapters, path)
	}
	m.mu.Unlock()
	if known != valid || old != power {
		m.emit(Event{Kind: AdapterChanged})
	}
}

// AdapterState reports whether an adapter exists and whether it is powered.
func (m *Manager) AdapterState(ctx context.Context) (present, powered bool) {
	var objects map[dbus.ObjectPath]map[string]map[string]dbus.Variant
	call := m.conn.Object(bluezBus, "/").CallWithContext(
		ctx, "org.freedesktop.DBus.ObjectManager.GetManagedObjects", 0)
	if call.Err != nil || call.Store(&objects) != nil {
		return false, false
	}
	for _, ifaces := range objects {
		props, ok := ifaces[adapterInterface]
		if !ok {
			continue
		}
		present = true
		if v, ok := props["Powered"]; ok {
			if p, ok := v.Value().(bool); ok && p {
				return true, true
			}
		}
	}
	return present, false
}

func (m *Manager) callDevice(ctx context.Context, address, method string) error {
	dev, ok := m.DeviceByAddress(address)
	if !ok || !dev.Paired {
		return fmt.Errorf("device %s: not paired", address)
	}
	call := m.conn.Object(bluezBus, dev.Path).CallWithContext(ctx, deviceInterface+"."+method, 0)
	if call.Err != nil {
		return fmt.Errorf("%s %s: %w", method, address, call.Err)
	}
	return nil
}

func (m *Manager) loadManagedObjects(ctx context.Context) error {
	var objects map[dbus.ObjectPath]map[string]map[string]dbus.Variant
	call := m.conn.Object(bluezBus, "/").CallWithContext(
		ctx, "org.freedesktop.DBus.ObjectManager.GetManagedObjects", 0)
	if call.Err != nil {
		return fmt.Errorf("listing BlueZ objects (is bluetoothd running?): %w", call.Err)
	}
	if err := call.Store(&objects); err != nil {
		return fmt.Errorf("decoding BlueZ objects: %w", err)
	}
	for path, ifaces := range objects {
		if props, ok := ifaces[adapterInterface]; ok {
			m.adapter(path, props)
		}
		if props, ok := ifaces[deviceInterface]; ok {
			m.upsert(path, props)
		}
	}
	return nil
}

func (m *Manager) handleSignal(sig *dbus.Signal) {
	switch sig.Name {
	case "org.freedesktop.DBus.ObjectManager.InterfacesAdded":
		if len(sig.Body) != 2 {
			return
		}
		path, _ := sig.Body[0].(dbus.ObjectPath)
		ifaces, _ := sig.Body[1].(map[string]map[string]dbus.Variant)
		if props, ok := ifaces[adapterInterface]; ok {
			m.adapter(path, props)
		}
		if props, ok := ifaces[deviceInterface]; ok {
			m.upsert(path, props)
		}
	case "org.freedesktop.DBus.ObjectManager.InterfacesRemoved":
		if len(sig.Body) != 2 {
			return
		}
		path, _ := sig.Body[0].(dbus.ObjectPath)
		names, _ := sig.Body[1].([]string)
		for _, n := range names {
			if n == adapterInterface {
				m.adapter(path, nil)
			}
			if n == deviceInterface {
				m.remove(path)
			}
		}
	case "org.freedesktop.DBus.Properties.PropertiesChanged":
		if len(sig.Body) < 2 {
			return
		}
		iface, _ := sig.Body[0].(string)
		if iface == adapterInterface {
			if props, ok := sig.Body[1].(map[string]dbus.Variant); ok {
				m.adapter(sig.Path, props)
			}
			return
		}
		if iface != deviceInterface {
			return
		}
		changed, _ := sig.Body[1].(map[string]dbus.Variant)
		m.applyChange(sig.Path, changed)
	}
}

func (m *Manager) upsert(path dbus.ObjectPath, props map[string]dbus.Variant) {
	m.mu.Lock()
	dev := m.devices[path]
	dev.Path = path
	applyProps(&dev, props)
	m.devices[path] = dev
	m.mu.Unlock()
	m.emit(Event{Kind: DeviceUpdated, Device: dev})
}

func (m *Manager) applyChange(path dbus.ObjectPath, changed map[string]dbus.Variant) {
	m.mu.Lock()
	dev, ok := m.devices[path]
	if !ok {
		m.mu.Unlock()
		return
	}
	before := dev
	applyProps(&dev, changed)
	// Ignore RSSI and advertisement churn. The LE scanner handles that
	// independently without rebuilding state or refreshing the tray.
	if dev == before {
		m.mu.Unlock()
		return
	}
	m.devices[path] = dev
	m.mu.Unlock()
	m.emit(Event{Kind: DeviceUpdated, Device: dev})
}

func (m *Manager) remove(path dbus.ObjectPath) {
	m.mu.Lock()
	dev, ok := m.devices[path]
	if ok {
		delete(m.devices, path)
	}
	m.mu.Unlock()
	if ok {
		m.emit(Event{Kind: DeviceRemoved, Device: dev})
	}
}

func (m *Manager) emit(ev Event) {
	select {
	case m.events <- ev:
	default:
		m.log.Warn("bluetooth event dropped; consumer too slow",
			"device", ev.Device.Address)
	}
}

func applyProps(dev *Device, props map[string]dbus.Variant) {
	for name, v := range props {
		switch name {
		case "Address":
			dev.Address, _ = v.Value().(string)
		case "Name":
			dev.Name, _ = v.Value().(string)
		case "Alias":
			dev.Alias, _ = v.Value().(string)
		case "Modalias":
			dev.Modalias, _ = v.Value().(string)
		case "Icon":
			dev.Icon, _ = v.Value().(string)
		case "Paired":
			dev.Paired, _ = v.Value().(bool)
		case "Connected":
			dev.Connected, _ = v.Value().(bool)
		}
	}
}
