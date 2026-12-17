package ble

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/godbus/dbus/v5"
)

const (
	bluezBus        = "org.bluez"
	adapterIface    = "org.bluez.Adapter1"
	deviceIface     = "org.bluez.Device1"
	propsIface      = "org.freedesktop.DBus.Properties"
	adapterPath     = dbus.ObjectPath("/org/bluez/hci0")
	restartCooldown = 10 * time.Second
)

// Scanner watches LE advertisements and emits decoded Apple accessory
// payloads. It keeps a BlueZ discovery session open for its lifetime;
// BlueZ reference-counts discovery, so this coexists with other clients
// (e.g. the GNOME Bluetooth panel).
type Scanner struct {
	log    *slog.Logger
	events chan Advertisement
}

// NewScanner creates a scanner; nothing happens until Run.
func NewScanner(log *slog.Logger) *Scanner {
	return &Scanner{log: log, events: make(chan Advertisement, 64)}
}

// Events returns the advertisement stream. Advertisements arrive several
// times per second per device, so the channel is lossy by design: a full
// buffer drops the oldest information, which the next advertisement
// supersedes anyway.
func (s *Scanner) Events() <-chan Advertisement { return s.events }

// Run keeps a discovery session alive and pumps advertisements until ctx is
// cancelled. Transient failures (adapter powered off, BlueZ restart) are
// retried rather than fatal — LE scanning is an accelerator, never a
// requirement.
func (s *Scanner) Run(ctx context.Context) error {
	for ctx.Err() == nil {
		if err := s.session(ctx); err != nil && ctx.Err() == nil {
			s.log.Debug("LE scan session ended; retrying", "err", err)
			select {
			case <-ctx.Done():
			case <-time.After(restartCooldown):
			}
		}
	}
	return ctx.Err()
}

func (s *Scanner) session(ctx context.Context) error {
	conn, err := dbus.ConnectSystemBus()
	if err != nil {
		return fmt.Errorf("connecting to system bus: %w", err)
	}
	defer conn.Close()

	if err := conn.AddMatchSignal(
		dbus.WithMatchSender(bluezBus),
		dbus.WithMatchInterface(propsIface),
		dbus.WithMatchMember("PropertiesChanged"),
		dbus.WithMatchArg(0, deviceIface),
	); err != nil {
		return fmt.Errorf("subscribing to device properties: %w", err)
	}
	if err := conn.AddMatchSignal(
		dbus.WithMatchSender(bluezBus),
		dbus.WithMatchInterface("org.freedesktop.DBus.ObjectManager"),
		dbus.WithMatchMember("InterfacesAdded"),
	); err != nil {
		return fmt.Errorf("subscribing to new devices: %w", err)
	}

	if err := conn.AddMatchSignal(
		dbus.WithMatchSender("org.freedesktop.DBus"),
		dbus.WithMatchInterface("org.freedesktop.DBus"),
		dbus.WithMatchMember("NameOwnerChanged"),
		dbus.WithMatchArg(0, bluezBus),
	); err != nil {
		return fmt.Errorf("subscribing to BlueZ lifecycle: %w", err)
	}
	if err := conn.AddMatchSignal(
		dbus.WithMatchSender(bluezBus),
		dbus.WithMatchInterface(propsIface),
		dbus.WithMatchMember("PropertiesChanged"),
		dbus.WithMatchArg(0, adapterIface),
	); err != nil {
		return fmt.Errorf("subscribing to adapter properties: %w", err)
	}

	adapter := conn.Object(bluezBus, adapterPath)
	// LE-only discovery with duplicates: without DuplicateData, BlueZ
	// coalesces repeats and state changes arrive late.
	filter := map[string]dbus.Variant{
		"Transport":     dbus.MakeVariant("le"),
		"DuplicateData": dbus.MakeVariant(true),
	}
	if call := adapter.CallWithContext(ctx, adapterIface+".SetDiscoveryFilter", 0,
		filter); call.Err != nil {
		return fmt.Errorf("setting discovery filter: %w", call.Err)
	}
	if call := adapter.CallWithContext(ctx, adapterIface+".StartDiscovery", 0); call.Err != nil {
		return fmt.Errorf("starting LE discovery: %w", call.Err)
	}
	s.log.Info("LE advertisement scanning active")
	defer func() {
		// Best effort: a fresh short context, since ctx is likely done.
		stopCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx),
			2*time.Second)
		defer cancel()
		adapter.CallWithContext(stopCtx, adapterIface+".StopDiscovery", 0)
		s.log.Info("LE advertisement scanning stopped")
	}()

	signals := make(chan *dbus.Signal, 128)
	conn.Signal(signals)

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case sig, ok := <-signals:
			if !ok {
				return fmt.Errorf("system bus signal stream closed")
			}
			if sig.Name == "org.freedesktop.DBus.NameOwnerChanged" {
				return fmt.Errorf("BlueZ restarted")
			}
			if sig.Path == adapterPath && len(sig.Body) >= 2 && sig.Body[0] == adapterIface {
				props, _ := sig.Body[1].(map[string]dbus.Variant)
				if props["Powered"].Value() == false || props["Discovering"].Value() == false {
					return fmt.Errorf("adapter discovery stopped")
				}
			}
			s.handleSignal(sig)
		}
	}
}

func (s *Scanner) handleSignal(sig *dbus.Signal) {
	var (
		props  map[string]dbus.Variant
		source dbus.ObjectPath
	)
	switch sig.Name {
	case propsIface + ".PropertiesChanged":
		if len(sig.Body) < 2 {
			return
		}
		if iface, _ := sig.Body[0].(string); iface != deviceIface {
			return
		}
		props, _ = sig.Body[1].(map[string]dbus.Variant)
		source = sig.Path
	case "org.freedesktop.DBus.ObjectManager.InterfacesAdded":
		if len(sig.Body) != 2 {
			return
		}
		// The signal is emitted on the manager path; the device path is
		// the first argument.
		source, _ = sig.Body[0].(dbus.ObjectPath)
		ifaces, _ := sig.Body[1].(map[string]map[string]dbus.Variant)
		props = ifaces[deviceIface]
	default:
		return
	}
	if props == nil {
		return
	}
	raw, ok := appleData(props)
	if !ok {
		return
	}
	var rssi int16
	if v, has := props["RSSI"]; has {
		rssi, _ = v.Value().(int16)
	}
	ad, ok := DecodeFrom(string(source), raw, rssi)
	if !ok {
		return
	}
	select {
	case s.events <- ad:
	default:
		// Lossy on purpose: the next advertisement carries the same state.
	}
}

// appleData extracts Apple manufacturer data from a property map.
func appleData(props map[string]dbus.Variant) ([]byte, bool) {
	v, has := props["ManufacturerData"]
	if !has {
		return nil, false
	}
	table, ok := v.Value().(map[uint16]dbus.Variant)
	if !ok {
		return nil, false
	}
	entry, has := table[AppleCompanyID]
	if !has {
		return nil, false
	}
	raw, ok := entry.Value().([]byte)
	if !ok || len(raw) == 0 {
		return nil, false
	}
	return raw, true
}
