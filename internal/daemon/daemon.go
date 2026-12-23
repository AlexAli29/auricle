// Package daemon wires Bluetooth tracking, AAP sessions, media auto-pause,
// notifications, the tray, and the IPC surface into the running service.
package daemon

import (
	"bytes"
	"cmp"
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"maps"
	"math"
	"os/exec"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"

	"github.com/AlexAli29/auricle/internal/airpods"
	"github.com/AlexAli29/auricle/internal/airpods/aap"
	"github.com/AlexAli29/auricle/internal/audio"
	"github.com/AlexAli29/auricle/internal/ble"
	"github.com/AlexAli29/auricle/internal/bluetooth"
	"github.com/AlexAli29/auricle/internal/branding"
	"github.com/AlexAli29/auricle/internal/headtrack"
	"github.com/AlexAli29/auricle/internal/ipc"
	"github.com/AlexAli29/auricle/internal/media"
	"github.com/AlexAli29/auricle/internal/notify"
	"github.com/AlexAli29/auricle/internal/settings"
	"github.com/AlexAli29/auricle/internal/spatial"
	"github.com/AlexAli29/auricle/internal/tray"
)

// Daemon is the composition root of the background service.
type Daemon struct {
	log      *slog.Logger
	bt       *bluetooth.Manager
	mediaCtl *media.Controller
	notifier *notify.Notifier
	audioCtl *audio.Controller
	store    *settings.Store
	server   *ipc.Server
	tray     *tray.Tray
	ble      *ble.Scanner
	// spatial owns the binaural renderer: provisioning, the PipeWire filter
	// graph, and steering it from head pose. Constructing it is free, so the
	// daemon always has one even where the feature cannot run.
	spatial   *spatial.Controller
	spatialMu sync.Mutex // serialize graph changes and motion subscriptions
	// batteries remembers last-known levels across restarts, so a shut
	// case (which reports nothing) still shows its last reading.
	batteries *batteryStore

	// stop cancels the root context (tray "Quit"); rootCtx is that context,
	// for work that must outlive a single device session.
	stop    context.CancelFunc
	rootCtx context.Context

	mu               sync.Mutex
	devices          map[string]*deviceRuntime // key: uppercase address
	workoutMu        sync.Mutex                // serializes sensor writes without holding mu
	manualDisconnect map[string]bool           // survives a BlueZ restart

	// bcastMu serializes snapshot+dedup+send end-to-end so an older state
	// can never be broadcast after (and overwrite) a newer one.
	bcastMu   sync.Mutex
	lastState []byte // last broadcast state (dedup)

	// trayKey is the device the tray currently displays; the tray's noise
	// menu must command the same device.
	trayKey string

	// effects carries side effects (media, notifications, tray) off the
	// AAP event path so state publishing is never delayed by them.
	effects chan func(context.Context)
}

// deviceRuntime is the daemon's live record of one recognized device.
type deviceRuntime struct {
	bt    bluetooth.Device
	model airpods.Model

	autoAttempts int
	nextAttempt  time.Time
	connecting   bool
	aapConnected bool
	aapClient    *aap.Client
	aapCancel    context.CancelFunc
	// Renew only the control channel for a silent settings write. Access
	// to this callback and the readback timers is serialized by Daemon.mu.
	renewControl  func()
	settingCheck  *time.Timer
	modeCheck     *time.Timer
	modeCandidate aap.NoiseMode
	// awaitingFirstReport marks a fresh AAP session: the next battery frame
	// triggers the "connected" notification. Inferring this from battery
	// values breaks after the first connection because levels are retained
	// across disconnects.
	awaitingFirstReport bool

	battery    ipc.BatteryState
	ear        ipc.EarState
	inEarCount int // -1 until the first ear report
	noiseMode  aap.NoiseMode
	// convAwareness is "on", "off", or "" until the accessory reports it.
	convAwareness string
	// settings holds every reported on/off setting, keyed by wire name;
	// levels holds reported numeric settings.
	settings     map[string]string
	levels       map[string]int
	audioProfile audio.Profile
	firmware     string
	modelNumber  string

	pausedByUs      bool
	lowBattNotified map[string]bool // component -> already notified this discharge cycle

	heartService  byte
	heartDisabled bool
	workout       *workout

	primarySide  string
	chargingSide string

	// adStateKey fingerprints the last proximity broadcast, so a real state
	// change can trigger an immediate re-read (see advertisements.go).
	adStateKey string
	// adSources remembers when each broadcasting BLE address was last
	// heard: a previously unheard address means a lid just moved.
	adSources map[string]time.Time

	// headSeq counts head-tracking samples pushed to clients.
	headSeq uint64

	// fusion turns raw sensor counts into a head pose. One per device
	// because the reference posture it captures is specific to how this
	// accessory currently sits in the wearer's ears.
	fusion   *headtrack.Fusion
	headAt   time.Time // estimated sample time on the host's monotonic clock
	sensorNS uint64    // previous timestamp on the accessory clock

	// burstActive/burstUntil drive the post-change refresh burst
	// (see scheduleRefreshBurst).
	burstActive bool
	burstUntil  time.Time
}

// New builds the daemon. It fails fast when the system bus or session bus is
// unreachable — without them the service is useless.
func New(log *slog.Logger, store *settings.Store) (*Daemon, error) {
	bt, err := bluetooth.NewManager(log)
	if err != nil {
		return nil, fmt.Errorf("bluetooth: %w", err)
	}
	mediaCtl, err := media.NewController(log)
	if err != nil {
		return nil, fmt.Errorf("media: %w", err)
	}
	notifier, err := notify.New(log)
	if err != nil {
		return nil, fmt.Errorf("notifications: %w", err)
	}
	d := &Daemon{
		log:              log,
		bt:               bt,
		mediaCtl:         mediaCtl,
		notifier:         notifier,
		audioCtl:         audio.NewController(log),
		store:            store,
		devices:          make(map[string]*deviceRuntime),
		manualDisconnect: make(map[string]bool),
		effects:          make(chan func(context.Context), 64),
		ble:              ble.NewScanner(log),
		batteries:        newBatteryStore(log),
		spatial:          spatial.NewController(log),
	}
	d.server = ipc.NewServer(log, func() any { return d.fullState() })
	d.registerHandlers()
	var quick func()
	if path, err := exec.LookPath(branding.DesktopPath()); err == nil {
		quick = func() {
			cmd := exec.Command(path, "--quick")
			if err := cmd.Start(); err != nil {
				log.Warn("cannot open quick controls", "err", err)
				return
			}
			go func() {
				if err := cmd.Wait(); err != nil {
					log.Warn("quick controls exited", "err", err)
				}
			}()
		}
	}
	d.tray = tray.New(log, tray.Callbacks{
		OnQuick:     quick,
		OnOpen:      d.openUI,
		OnNoiseMode: d.trayNoiseMode,
		OnQuit:      func() { d.stop() },
	})
	store.OnChange(func(s settings.Settings) {
		d.server.Broadcast("settings", s)
		d.refreshTray()
	})
	return d, nil
}

// Run starts every subsystem and blocks until ctx is cancelled.
func (d *Daemon) Run(ctx context.Context) error {
	ctx, cancel := context.WithCancel(ctx)
	d.stop = cancel
	d.rootCtx = ctx
	defer cancel()

	errs := make(chan error, 3)
	go func() { errs <- d.bt.Run(ctx) }()
	go func() { errs <- d.server.Run(ctx) }()
	if d.store.Get().TrayEnabled {
		go func() {
			// At login the StatusNotifier host (GNOME's AppIndicator
			// extension) comes up after us; registering too early fails
			// permanently, so wait for it first.
			if !waitForTrayHost(ctx, d.log) {
				return
			}
			if err := d.tray.Run(ctx); err != nil && ctx.Err() == nil {
				// A missing tray host must never kill the daemon.
				d.log.Warn("tray unavailable", "err", err)
			}
		}()
	}

	go d.effectLoop(ctx)
	devicesDone := make(chan struct{})
	go func() {
		defer close(devicesDone)
		d.deviceLoop(ctx)
	}()
	// Let the device loop restore a borrowed output before the process exits.
	defer func() {
		cancel()
		<-devicesDone
	}()
	go d.observeSpatial(ctx)

	// Persist remembered levels periodically and once on the way out, so
	// they survive a reboot without writing on every single update.
	go func() {
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				d.batteries.flush()
				return
			case <-ticker.C:
				d.batteries.flush()
			}
		}
	}()

	if d.store.Get().FastUpdates {
		go func() {
			if err := d.ble.Run(ctx); err != nil && ctx.Err() == nil {
				d.log.Warn("LE scanning unavailable", "err", err)
			}
		}()
		go d.advertisementLoop(ctx)
	}

	select {
	case <-ctx.Done():
		return nil
	case err := <-errs:
		if ctx.Err() != nil {
			return nil
		}
		return err
	}
}

// deviceLoop consumes Bluetooth events and manages AAP session lifecycles.
func (d *Daemon) deviceLoop(ctx context.Context) {
	// Prime from the current adapter state.
	for _, dev := range d.bt.Devices() {
		d.handleDeviceUpdate(ctx, dev)
	}
	d.broadcastState()

	// Bluetooth events are change *hints* — they can be dropped under
	// bursts (the manager's channel is bounded). Periodically reconcile
	// against the authoritative device list so a missed Connected
	// transition never sticks.
	resync := time.NewTicker(30 * time.Second)
	defer resync.Stop()

	// The renderer owns a child process and a virtual sink; both must go when
	// the daemon does, or the user is left with a phantom output device.
	defer func() {
		d.spatialMu.Lock()
		defer d.spatialMu.Unlock()
		if err := d.spatial.Close(); err != nil {
			d.log.Debug("closing spatial renderer", "err", err)
		}
	}()

	for {
		select {
		case <-ctx.Done():
			return
		case <-resync.C:
			d.reconcileDevices(ctx, d.bt.Devices())
			d.tryAutoConnect(ctx, time.Now())
			d.broadcastState()
		case ev, ok := <-d.bt.Events():
			if !ok {
				return
			}
			switch ev.Kind {
			case bluetooth.DeviceUpdated:
				d.handleDeviceUpdate(ctx, ev.Device)
			case bluetooth.DeviceRemoved:
				d.handleDeviceRemoved(ev.Device)
			}
			d.broadcastState()
		}
	}
}

func (d *Daemon) handleDeviceUpdate(ctx context.Context, dev bluetooth.Device) {
	key := strings.ToUpper(dev.Address)
	d.mu.Lock()
	rt, known := d.devices[key]
	var number string
	if known {
		number = rt.modelNumber
	}
	model, isAirPods := airpods.IdentifyWithNumber(dev.Modalias, displayName(dev), number)
	if !isAirPods || !dev.Paired {
		d.mu.Unlock()
		d.handleDeviceRemoved(dev)
		return
	}
	if !known {
		rt = &deviceRuntime{
			inEarCount:      -1,
			lowBattNotified: make(map[string]bool),
			adSources:       make(map[string]time.Time),
			battery:         unknownBattery(),
			ear:             ipc.EarState{Primary: "unknown", Secondary: "unknown"},
		}
		// Seed from the previous run: a shut case reports nothing, so
		// without this the levels show as dashes until it is next opened.
		if remembered, ok := d.batteries.restore(key); ok {
			rt.battery = remembered
		}
		d.devices[key] = rt
		d.log.Info("tracking device", "address", dev.Address, "model", model.Name)
	}
	wasConnected := known && rt.bt.Connected
	rt.bt = dev
	rt.model = model
	if dev.Connected {
		rt.connecting = false
		rt.autoAttempts = 0
		rt.nextAttempt = time.Time{}
	}
	startAAP := dev.Connected && rt.aapCancel == nil
	dropAAP := !dev.Connected && rt.aapCancel != nil
	var cancel context.CancelFunc
	if dropAAP {
		cancel = rt.aapCancel
		rt.aapCancel = nil
		d.resetLiveState(rt)
		rt.nextAttempt = time.Now().Add(5 * time.Second)
	}
	d.mu.Unlock()

	switch {
	case startAAP:
		aapCtx, aapCancel := context.WithCancel(ctx)
		d.mu.Lock()
		rt.aapCancel = aapCancel
		rt.awaitingFirstReport = true
		d.mu.Unlock()
		go d.runAAPSession(aapCtx, key, model.Caps.HeartRate)
		go d.refreshAudioProfile(aapCtx, key)
	case dropAAP:
		cancel()
	}

	if !dev.Connected && (!known || dropAAP) && d.store.Get().AutoConnect {
		// Give BlueZ time to populate the complete paired list on login.
		time.AfterFunc(5*time.Second, func() { d.tryAutoConnect(ctx, time.Now()) })
	}
	if !wasConnected && dev.Connected {
		d.log.Info("device connected", "address", dev.Address)
	}
	// Tray updates talk D-Bus; keep them off the path that publishes state.
	d.enqueue(func(context.Context) { d.refreshTray() })
}

func (d *Daemon) handleDeviceRemoved(dev bluetooth.Device) {
	key := strings.ToUpper(dev.Address)
	d.mu.Lock()
	rt, known := d.devices[key]
	var cancel context.CancelFunc
	if !known || rt.bt.Path != dev.Path {
		d.mu.Unlock()
		return
	}
	cancel = rt.aapCancel
	rt.stopChecks()
	rt.clearWorkout()
	delete(d.devices, key)
	d.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	d.enqueue(func(context.Context) { d.refreshTray() })
}

// resetLiveState clears everything only valid while connected. Battery is
// kept (last known values are still useful), but live indicators reset.
func (d *Daemon) resetLiveState(rt *deviceRuntime) {
	rt.stopChecks()
	rt.clearWorkout()
	rt.heartService, rt.heartDisabled = 0, false
	rt.aapConnected = false
	rt.aapClient = nil
	rt.settings, rt.levels, rt.convAwareness = nil, nil, ""
	rt.primarySide, rt.chargingSide = "", ""
	invalidateSensors(rt)
	rt.ear = ipc.EarState{Primary: "unknown", Secondary: "unknown"}
	rt.inEarCount = -1
	rt.noiseMode = aap.NoiseModeUnknown
	if !rt.bt.Connected {
		rt.audioProfile = audio.ProfileUnknown
	}
	for _, c := range []*ipc.ComponentBattery{&rt.battery.Left, &rt.battery.Right, &rt.battery.Case} {
		c.Present = false
		c.Charging = false
	}
}

// runAAPSession keeps one AAP connection alive (with backoff) while the
// device stays Bluetooth-connected.
func (d *Daemon) runAAPSession(ctx context.Context, key string, pro3 bool) {
	backoff := 2 * time.Second
	const maxBackoff = 30 * time.Second
	var replacing *deviceRuntime
	for ctx.Err() == nil {
		var client *aap.Client
		var err error
		if replacing != nil {
			client, err = aap.ReadbackSession(ctx, key, d.log)
		} else {
			client, err = aap.Dial(ctx, key, d.log, pro3)
		}
		if err != nil {
			if replacing != nil {
				d.mu.Lock()
				if d.devices[key] == replacing && ctx.Err() == nil {
					d.resetLiveState(replacing)
				}
				d.mu.Unlock()
				replacing = nil
				d.broadcastState()
			}
			d.log.Warn("AAP dial failed", "address", key, "err", err, "retry_in", backoff)
			select {
			case <-ctx.Done():
				return
			case <-time.After(backoff):
			}
			backoff = min(backoff*2, maxBackoff)
			continue
		}
		d.log.Info("AAP channel dialed; waiting for device data", "address", key)
		// aapConnected stays false until the device actually sends a frame:
		// some firmware accepts the channel but never speaks, and the UI
		// must reflect that honestly ("limited info").
		session, stopSession := context.WithCancel(ctx)
		replacing = nil
		d.mu.Lock()
		if rt := d.devices[key]; rt != nil && ctx.Err() == nil && rt.bt.Connected && rt.bt.Paired {
			rt.aapClient = client
			if pro3 {
				rt.renewControl = func() {
					rt.stopChecks()
					replacing = rt
					rt.aapClient = nil
					stopSession()
				}
			}
		}
		d.mu.Unlock()
		d.broadcastState()

		runErr := make(chan error, 1)
		go func() { runErr <- client.Run(session) }()
		// A new AAP connection can have an empty subscription even if
		// PipeWire is still rendering the same tracked device.
		d.spatialMu.Lock()
		if st := d.spatial.Status(); session.Err() == nil && st.Active && st.Mode == "tracked" && st.Address == key {
			if err := client.SetHeadTracking(true); err != nil {
				d.log.Warn("resuming motion", "err", err)
			}
		}
		d.spatialMu.Unlock()
		for ev := range client.Events() {
			backoff = 2 * time.Second
			d.handleAAPEvent(key, client, ev)
		}
		err = <-runErr
		stopSession()

		d.mu.Lock()
		// Guard against clobbering a replacement session that started
		// while this one was tearing down.
		if rt := d.devices[key]; rt != nil && rt.aapClient == client {
			d.resetLiveState(rt)
		}
		d.mu.Unlock()
		if replacing != nil {
			// Keep the last confirmed readings during a deliberate, brief
			// refresh. Never disconnect BlueZ or replay the setting write.
			select {
			case <-ctx.Done():
				return
			case <-time.After(100 * time.Millisecond):
				continue
			}
		}
		d.broadcastState()

		if ctx.Err() == nil {
			d.log.Warn("AAP session ended; will retry", "address", key, "err", err)
			select {
			case <-ctx.Done():
				return
			case <-time.After(backoff):
			}
			backoff = min(backoff*2, maxBackoff)
		}
	}
}

// handleAAPEvent applies one accessory frame: state is updated and
// published synchronously, side effects are queued.
func (d *Daemon) handleAAPEvent(key string, client *aap.Client, ev aap.Event) {
	d.mu.Lock()
	rt := d.devices[key]
	if rt == nil || rt.aapClient != client || !rt.bt.Paired || !rt.bt.Connected {
		d.mu.Unlock()
		return
	}
	if !rt.aapConnected {
		rt.aapConnected = true // first frame proves the channel is alive
		d.log.Info("AAP channel active", "address", key)
	}

	var (
		notifyConnect  string
		lowBatt        []string
		refreshClient  *aap.Client
		earTransition  int // -1 none; else new in-ear count
		prevInEarCount = rt.inEarCount
	)
	earTransition = -1

	switch {
	case ev.Battery != nil:
		firstReport := rt.awaitingFirstReport
		rt.awaitingFirstReport = false
		if d.log.Enabled(context.Background(), slog.LevelDebug) {
			d.log.Debug("battery frame", "address", key,
				"components", formatReadings(ev.Battery))
		}
		prevCase := rt.battery.Case
		applyBattery(&rt.battery, ev.Battery)
		if prevCase.Present != rt.battery.Case.Present {
			d.log.Debug("case reporting changed", "address", key,
				"now_reporting", rt.battery.Case.Present,
				"level", rt.battery.Case.Level)
		}
		rt.chargingSide = chargingSide(ev.Battery)
		s := d.store.Get()
		if firstReport && s.NotifyConnect {
			notifyConnect = rt.batteryLine()
		}
		if s.NotifyLowBattery {
			lowBatt = lowBatteryCrossings(rt, s.LowBatteryThreshold)
		}
	case ev.Ear != nil:
		newEar := ipc.EarState{
			Primary:   ev.Ear.Primary.String(),
			Secondary: ev.Ear.Secondary.String(),
		}
		d.log.Debug("ear frame", "address", key,
			"primary", newEar.Primary, "secondary", newEar.Secondary)
		// Placement CHANGES (bud stowed/removed, lid opened) mean battery
		// and case state just changed too — ask for it now instead of
		// waiting for the next spontaneous push. Refresh responses echo
		// the current (unchanged) placement, so the equality guard is what
		// prevents a request/response feedback loop. The write itself
		// happens after d.mu is released (it can block on the socket).
		if newEar != rt.ear {
			rt.chargingSide = ""
			invalidateSensors(rt)
			refreshClient = rt.aapClient
		}
		rt.ear = newEar
		count := 0
		for _, p := range []aap.EarPlacement{ev.Ear.Primary, ev.Ear.Secondary} {
			if p == aap.PlacementInEar {
				count++
			}
		}
		if newEar.Primary != "unknown" && newEar.Secondary != "unknown" {
			rt.inEarCount = count
			earTransition = count
		}
	case ev.PrimaryBud != nil:
		side := map[aap.Component]string{aap.ComponentLeft: "left", aap.ComponentRight: "right"}[*ev.PrimaryBud]
		if side != rt.primarySide {
			invalidateSensors(rt)
			rt.primarySide, rt.chargingSide = side, ""
			// A previous asymmetric report belongs to the old pair of roles.
			if rt.ear.Primary != rt.ear.Secondary {
				rt.ear = ipc.EarState{Primary: "unknown", Secondary: "unknown"}
				refreshClient = rt.aapClient
			}
		}
	case ev.Setting != nil:
		d.log.Debug("setting frame", "address", key,
			"identifier", fmt.Sprintf("%#02x", ev.Setting.Identifier),
			"value", fmt.Sprintf("%#02x", ev.Setting.Value))
		if ev.Setting.Identifier == aap.SettingHeartRate {
			on, valid := ev.Setting.Bool()
			rt.heartDisabled = !valid || !on
			if rt.heartDisabled && rt.workout != nil {
				owner := rt.workout.owner
				go d.stopWorkout(key, owner)
			}
		}
		if mode, isNoise := ev.Setting.NoiseMode(); isNoise {
			if d.observeMode(key, rt, client, mode) {
				go func() {
					if err := client.RequestMode(); err != nil {
						d.log.Debug("listening mode readback failed", "err", err)
					}
				}()
			}
		}
		if name, known := aap.LevelSettingName(ev.Setting.Identifier); known &&
			aap.ValidLevel(ev.Setting.Identifier, int(ev.Setting.Value)) {
			if rt.levels == nil {
				rt.levels = make(map[string]int)
			}
			rt.levels[name] = int(ev.Setting.Value)
		}
		if on, valid := ev.Setting.Bool(); valid {
			if name, known := aap.BoolSettingName(ev.Setting.Identifier); known {
				if rt.settings == nil {
					rt.settings = make(map[string]string)
				}
				rt.settings[name] = map[bool]string{true: "on", false: "off"}[on]
				if ev.Setting.Identifier == aap.SettingConversationAwareness {
					rt.convAwareness = rt.settings[name]
				}
			}
		}
	case ev.HeartService != 0:
		// Newer firmware can advertise both services, but only accept
		// requests on the newer command endpoint.
		if rt.model.Caps.HeartRate {
			rt.heartService = max(rt.heartService, ev.HeartService)
		}
	case ev.Heart != nil:
		owner, msg := rt.heartReport(key, ev.Heart)
		d.mu.Unlock()
		if owner != nil {
			d.server.Send(owner, "heart_rate", msg)
		}
		return
	case ev.Head != nil:
		// Head samples arrive ~25 Hz. They are pushed as their own light
		// event rather than folded into the full state, which would make
		// every client re-render the whole device view 25 times a second.
		sample := ev.Head.Axes
		raw := hex.EncodeToString(ev.Head.Raw)
		rt.headSeq++
		seq := rt.headSeq

		d.updateHeadLocked(rt, key, sample, raw, seq, ev.Head)
		return
	case ev.Metadata != nil:
		// Newer firmware puts an opaque numeric blob where older models
		// report a short version string; hide implausible values.
		if len(ev.Metadata.FirmwareVersion) <= 12 {
			rt.firmware = ev.Metadata.FirmwareVersion
		}
		rt.modelNumber = ev.Metadata.ModelNumber
		if m, ok := airpods.IdentifyWithNumber(rt.bt.Modalias, displayName(rt.bt), rt.modelNumber); ok {
			rt.model = m
		}
	case ev.Unknown != nil:
		d.log.Debug("unknown AAP frame", "address", key,
			"opcode", fmt.Sprintf("%#04x", ev.Unknown.Opcode))
	}
	name := displayName(rt.bt)
	d.mu.Unlock()

	// Publish state FIRST: the UI must never wait on media pausing,
	// notifications, or the tray — those involve D-Bus round trips to
	// third-party apps and can take hundreds of milliseconds each. This is
	// what makes state changes feel instant.
	d.broadcastState()

	// Everything below is a side effect. Queue it on the serial effects
	// worker so ordering is preserved (pause before resume) while this
	// event loop stays free to read the next AAP frame immediately.
	if refreshClient != nil {
		// A placement change means a bud or the case just woke; their real
		// levels only exist once the accessory has synced, so keep asking
		// across the next few seconds instead of once.
		d.scheduleRefreshBurst(key)
	}

	d.enqueue(func(bg context.Context) {
		if notifyConnect != "" {
			d.notifier.Send(bg, "connect", name+" connected", notifyConnect, "")
		}
		for _, msg := range lowBatt {
			d.notifier.Send(bg, "low-battery", "Battery low", msg,
				"battery-caution-symbolic")
		}
		if earTransition >= 0 && earTransition != prevInEarCount {
			// Recheck ownership after earlier queued pause/play effects.
			d.mu.Lock()
			current := d.devices[key]
			resume := current == rt && rt.pausedByUs
			d.mu.Unlock()
			if current == rt {
				d.handleEarTransition(bg, key, prevInEarCount, earTransition, resume)
			}
		}
		d.refreshTray()
	})
}

// refreshBurstSchedule is when to re-read exact values after the accessory
// changes state. Earbuds and their case do not know each other's battery
// while they are apart: opening the lid wakes them, and only after they
// sync does the connected bud have real values to report. A single request
// at the moment of the change therefore usually returns the old data, so
// the burst keeps asking across the window in which the sync lands.
const (
	// refreshBurstWindow is how long to keep re-reading after a change.
	// A lid opening is detected from the airwaves several seconds before
	// the sleeping bud has woken and synced, so the burst must still be
	// running when its real values finally exist.
	refreshBurstWindow = 14 * time.Second

	// refreshBurstInterval paces the burst. Each request is a single small
	// frame on an already-open channel.
	refreshBurstInterval = 700 * time.Millisecond
)

// scheduleRefreshBurst re-reads exact values repeatedly for a few seconds.
// Re-triggering extends the window rather than starting a second burst.
func (d *Daemon) scheduleRefreshBurst(key string) {
	d.mu.Lock()
	rt := d.devices[key]
	if rt == nil || rt.aapClient == nil {
		d.mu.Unlock()
		return
	}
	rt.burstUntil = time.Now().Add(refreshBurstWindow)
	if rt.burstActive {
		d.mu.Unlock() // an existing burst picks up the extended deadline
		return
	}
	rt.burstActive = true
	d.mu.Unlock()

	go func() {
		defer func() {
			d.mu.Lock()
			if rt := d.devices[key]; rt != nil {
				rt.burstActive = false
			}
			d.mu.Unlock()
		}()
		for {
			d.mu.Lock()
			rt := d.devices[key]
			if rt == nil || rt.aapClient == nil || time.Now().After(rt.burstUntil) {
				d.mu.Unlock()
				return
			}
			client := rt.aapClient
			d.mu.Unlock()

			if err := client.RequestRefresh(); err != nil {
				return
			}
			select {
			case <-d.rootCtx.Done():
				return
			case <-time.After(refreshBurstInterval):
			}
		}
	}()
}

// enqueue hands a side effect to the serial worker. It never blocks the
// caller; if the worker is hopelessly behind, the effect is dropped rather
// than delaying live state updates.
func (d *Daemon) enqueue(fn func(context.Context)) {
	select {
	case d.effects <- fn:
	default:
		d.log.Warn("side-effect queue full; dropping one effect")
	}
}

// effectLoop runs queued side effects one at a time, off the event path.
func (d *Daemon) effectLoop(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case fn := <-d.effects:
			fn(ctx)
		}
	}
}

// handleEarTransition implements auto-pause/resume.
func (d *Daemon) handleEarTransition(ctx context.Context, key string, prev, now int, pausedByUs bool) {
	s := d.store.Get()
	if now < prev { // bud(s) removed
		shouldPause := s.AutoPause && (now == 0 || s.PauseOnSingleEar)
		if shouldPause {
			d.log.Info("ear removed; pausing media", "in_ear", now)
			d.mediaCtl.PauseAll(ctx)
			d.setPausedByUs(key, d.mediaCtl.HasPausedPlayers())
		}
		return
	}
	// Bud(s) inserted.
	if s.AutoResume && pausedByUs && shouldResume(prev, now) {
		d.log.Info("ear inserted; resuming media", "in_ear", now)
		d.mediaCtl.Resume(ctx)
		d.setPausedByUs(key, false)
	}
}

// shouldResume decides whether an insertion should resume playback, given the
// in-ear count before and after.
//
// Any insertion resumes, rather than waiting for a fixed number of buds. The
// previous rule required a count of two whenever "pause when one bud is
// removed" was enabled, which made resuming impossible for anyone using a
// single bud: taking it out paused, putting it back reached a count of one, and
// the threshold of two could never be met. Symmetrical-looking, but it assumed
// both buds were worn.
//
// prev is negative after a reconnect, because the live count is cleared while
// disconnected. That still reads as an insertion here, which is what allows
// playback to resume when the accessory drops the connection on removal and
// re-establishes it on insertion.
func shouldResume(prev, now int) bool {
	return now > prev && now > 0
}

func (d *Daemon) setPausedByUs(key string, v bool) {
	d.mu.Lock()
	if rt := d.devices[key]; rt != nil {
		rt.pausedByUs = v
	}
	d.mu.Unlock()
}

func (d *Daemon) refreshAudioProfile(ctx context.Context, key string) {
	// The PipeWire card materializes a moment after the Bluetooth
	// connection, so retry briefly before giving up.
	for attempt := 0; ; attempt++ {
		profile := d.audioCtl.CurrentProfile(ctx, key)
		d.mu.Lock()
		if rt := d.devices[key]; rt != nil && rt.bt.Connected && ctx.Err() == nil {
			rt.audioProfile = profile
		}
		d.mu.Unlock()
		d.broadcastState()
		if profile != audio.ProfileUnknown || attempt >= 3 {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(3 * time.Second):
		}
	}
}

// --- Presentation helpers ---

func (d *Daemon) openUI() {
	// Try the desktop entry first (correct activation, startup notification),
	// then fall back to the binary on PATH. Reap children — an un-Waited
	// process stays a zombie for the daemon's lifetime.
	cmd := exec.Command("gtk-launch", branding.AppID)
	if err := cmd.Start(); err == nil {
		go func() { _ = cmd.Wait() }()
		return
	}
	cmd = exec.Command(branding.UIName)
	if err := cmd.Start(); err != nil {
		d.log.Warn("cannot launch UI", "err", err)
		return
	}
	go func() { _ = cmd.Wait() }()
}

func (d *Daemon) trayNoiseMode(mode string) {
	m, err := aap.NoiseModeFromString(mode)
	if err != nil {
		return
	}
	// Command the device the tray displays — with several connected
	// devices, "first with a client" may not be the one shown.
	d.mu.Lock()
	var client *aap.Client
	if rt := d.devices[d.trayKey]; rt != nil && rt.supportsModes(1<<(m-1)) {
		client = rt.aapClient
	}
	d.mu.Unlock()
	if client == nil {
		return
	}
	if err := client.SetNoiseMode(m); err != nil {
		d.log.Warn("tray: setting noise mode", "err", err)
	}
}

// trayDeviceKey picks the device the tray represents, deterministically:
// connected first, then lowest address (same order as fullState).
func trayDeviceKey(devices map[string]*deviceRuntime) string {
	best := ""
	for key, rt := range devices {
		if !rt.bt.Connected {
			continue
		}
		if best == "" || key < best {
			best = key
		}
	}
	return best
}

func (d *Daemon) refreshTray() {
	st := tray.Status{}
	s := d.store.Get()
	if !s.TrayEnabled {
		return
	}
	d.mu.Lock()
	d.trayKey = trayDeviceKey(d.devices)
	if rt := d.devices[d.trayKey]; rt != nil {
		st.Connected = true
		st.DeviceName = displayName(rt.bt)
		st.BatteryLine = rt.batteryLine()
		st.NoiseMode = rt.noiseMode.String()
		st.NoiseControl = rt.aapConnected && rt.model.Caps.NoiseControl
		st.AdaptiveMode = rt.supportsModes(8)
		st.OffMode = rt.supportsModes(1)
	}
	d.mu.Unlock()
	d.tray.Update(st)
}

// BlueZ can report a transport before pairing finishes. Only advertise an
// exact product on an active link. An alias or an LE sighting is insufficient.
func introductions(devices []bluetooth.Device) []ipc.Introduction {
	var result []ipc.Introduction
	for _, dev := range devices {
		if dev.Address == "" || dev.Paired || !dev.Connected {
			continue
		}
		m, ok := airpods.Identify(dev.Modalias, "")
		if ok && m.ID != "" {
			result = append(result, ipc.Introduction{Address: strings.ToUpper(dev.Address), ModelID: m.ID, Name: m.Name})
		}
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Address < result[j].Address })
	return result
}

// fullState builds the IPC state snapshot.
func (d *Daemon) fullState() ipc.FullState {
	// Gathered before taking the lock: Status may probe PATH and the
	// filesystem for the renderer's prerequisites, and that must not happen
	// while the daemon's main lock is held.
	st := d.spatialStatus()
	var active []ipc.Introduction
	var powered *bool
	if d.bt != nil {
		powered = d.bt.Powered()
		active = introductions(d.bt.Devices())
	}

	d.mu.Lock()
	defer d.mu.Unlock()
	fs := ipc.FullState{DaemonVersion: branding.Version, Devices: []ipc.DeviceState{}, BluetoothPowered: powered}
	fs.Spatial = st
	for _, candidate := range active {
		if d.devices[candidate.Address] == nil {
			fs.Introductions = append(fs.Introductions, candidate)
		}
	}
	for _, rt := range d.devices {
		ear, wornSide, stowedSide := rt.placement()
		fs.Devices = append(fs.Devices, ipc.DeviceState{
			Address:               rt.bt.Address,
			Name:                  displayName(rt.bt),
			Model:                 rt.model.Name,
			ModelID:               rt.model.ID,
			ModelKind:             string(rt.model.Kind),
			Paired:                rt.bt.Paired,
			Connected:             rt.bt.Connected,
			Connecting:            rt.connecting,
			AAPConnected:          rt.aapConnected,
			HeartRateEnabled:      rt.workout != nil,
			HeartRateService:      rt.heartService,
			Battery:               rt.battery,
			WornSide:              wornSide,
			StowedSide:            stowedSide,
			Ear:                   ear,
			NoiseMode:             rt.noiseMode.String(),
			ConversationAwareness: cmp.Or(rt.convAwareness, "unknown"),
			Settings:              maps.Clone(rt.settings),
			Levels:                maps.Clone(rt.levels),
			Capabilities:          ipc.Capabilities(rt.model.Caps),
			AudioProfile:          string(rt.audioProfile),
			Firmware:              rt.firmware,
			ModelNumber:           rt.modelNumber,
		})
	}
	sort.Slice(fs.Devices, func(i, j int) bool {
		if fs.Devices[i].Connected != fs.Devices[j].Connected {
			return fs.Devices[i].Connected
		}
		return fs.Devices[i].Address < fs.Devices[j].Address
	})
	return fs
}

// broadcastState pushes the full state to clients, but only when it
// actually differs from the last broadcast — refresh bursts mostly echo
// unchanged values, and re-broadcasting them makes every client re-render
// for nothing. bcastMu makes snapshot→dedup→send atomic; without it two
// racing callers can put the older snapshot on the wire last.
func (d *Daemon) broadcastState() {
	d.bcastMu.Lock()
	defer d.bcastMu.Unlock()
	fs := d.fullState()
	raw, err := json.Marshal(fs)
	if err != nil {
		return
	}
	if bytes.Equal(raw, d.lastState) {
		return
	}
	d.lastState = raw
	d.server.Broadcast("state", fs)

	// Remember the levels so they survive a restart or reboot.
	d.mu.Lock()
	for key, rt := range d.devices {
		d.batteries.remember(key, rt.battery)
	}
	d.mu.Unlock()
}

func invalidateSensors(rt *deviceRuntime) {
	rt.fusion = nil
	rt.headAt = time.Time{}
	rt.sensorNS = 0
}

// waitForTrayHost polls the session bus until a StatusNotifier host is
// available (or ~3 minutes pass). Returns false when none appeared.
func waitForTrayHost(ctx context.Context, log *slog.Logger) bool {
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		log.Warn("tray: cannot reach session bus", "err", err)
		return false
	}
	defer conn.Close()
	for attempt := range 36 {
		var owned bool
		err := conn.BusObject().Call("org.freedesktop.DBus.NameHasOwner", 0,
			"org.kde.StatusNotifierWatcher").Store(&owned)
		if err == nil && owned {
			return true
		}
		if attempt == 0 {
			log.Info("tray: waiting for a StatusNotifier host")
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(5 * time.Second):
		}
	}
	log.Warn("tray: no StatusNotifier host appeared; tray disabled this session")
	return false
}

// --- Pure helpers ---

func displayName(dev bluetooth.Device) string {
	if dev.Alias != "" {
		return dev.Alias
	}
	return dev.Name
}

func unknownBattery() ipc.BatteryState {
	u := ipc.ComponentBattery{Level: -1}
	return ipc.BatteryState{Left: u, Right: u, Case: u}
}

func applyBattery(b *ipc.BatteryState, readings []aap.BatteryReading) {
	for _, r := range readings {
		var cb ipc.ComponentBattery
		if r.State == aap.ChargeStateDisconnected || r.Level < 0 {
			// Sleeping component (e.g. the case with its lid closed, or a
			// bud dormant inside it): keep the last known level so the UI
			// can show a stale reading instead of nothing, like other
			// platforms do.
			// Keep the charging flag as well as the level: a case that is
			// plugged in stays plugged in while its lid is shut, and
			// dropping the flag made the bolt blink in and out as the
			// component stopped and resumed reporting.
			prev := componentFor(b, r.Component)
			cb = ipc.ComponentBattery{
				Level:    prev.Level,
				Charging: prev.Charging,
				Present:  false,
			}
		} else {
			cb = ipc.ComponentBattery{
				Level:    r.Level,
				Charging: r.State == aap.ChargeStateCharging,
				Present:  true,
			}
		}
		switch r.Component {
		case aap.ComponentLeft:
			b.Left = cb
		case aap.ComponentRight:
			b.Right = cb
		case aap.ComponentCase:
			b.Case = cb
		case aap.ComponentHeadset:
			// Single-battery models: mirror into both buds for the UI.
			b.Left, b.Right = cb, cb
		}
	}
}

// componentFor returns the current stored reading for a component.
func componentFor(b *ipc.BatteryState, c aap.Component) ipc.ComponentBattery {
	switch c {
	case aap.ComponentLeft, aap.ComponentHeadset:
		return b.Left
	case aap.ComponentRight:
		return b.Right
	case aap.ComponentCase:
		return b.Case
	default:
		return ipc.ComponentBattery{Level: -1}
	}
}

// lowBatteryCrossings returns notification messages for components that just
// dropped below the threshold, and re-arms components that recovered.
func lowBatteryCrossings(rt *deviceRuntime, threshold int) []string {
	var msgs []string
	check := func(label string, c ipc.ComponentBattery) {
		if !c.Present || c.Level < 0 {
			return
		}
		notified := rt.lowBattNotified[label]
		switch {
		case c.Charging || c.Level >= threshold+10:
			rt.lowBattNotified[label] = false
		case c.Level < threshold && !notified && !c.Charging:
			rt.lowBattNotified[label] = true
			msgs = append(msgs, fmt.Sprintf("%s %s at %d%%", displayName(rt.bt), label, c.Level))
		}
	}
	if rt.model.Kind == airpods.KindAirPodsMax {
		check("battery", rt.battery.Left)
		return msgs
	}
	check("left earbud", rt.battery.Left)
	check("right earbud", rt.battery.Right)
	check("case", rt.battery.Case)
	return msgs
}

// formatReadings renders raw battery components in packet order, for
// diagnosing how the accessory attributes levels to physical sides.
func formatReadings(readings []aap.BatteryReading) string {
	parts := make([]string, 0, len(readings))
	for _, r := range readings {
		name := fmt.Sprintf("id%#02x", byte(r.Component))
		switch r.Component {
		case aap.ComponentLeft:
			name = "left(0x04)"
		case aap.ComponentRight:
			name = "right(0x02)"
		case aap.ComponentCase:
			name = "case(0x08)"
		case aap.ComponentHeadset:
			name = "headset(0x01)"
		}
		parts = append(parts, fmt.Sprintf("%s=%d/state%#02x", name, r.Level, byte(r.State)))
	}
	return strings.Join(parts, " ")
}

func (rt *deviceRuntime) batteryLine() string {
	b := rt.battery
	var parts []string
	add := func(label string, c ipc.ComponentBattery) {
		if c.Present && c.Level >= 0 {
			bolt := ""
			if c.Charging {
				bolt = "⚡"
			}
			parts = append(parts, fmt.Sprintf("%s %d%%%s", label, c.Level, bolt))
		}
	}
	if rt.model.Kind == airpods.KindAirPodsMax {
		add("Headphones", b.Left)
	} else {
		add("Left", b.Left)
		add("Right", b.Right)
		add("Case", b.Case)
	}
	return strings.Join(parts, " · ")
}

// round1 trims a pose angle to one decimal. Head samples arrive 25 times a
// second and full float precision would make every broadcast differ in noise
// far below what a readout can show.
func round1(v float64) float64 {
	return math.Round(v*10) / 10
}
