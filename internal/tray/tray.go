// Package tray provides the StatusNotifierItem (tray icon) presence of the
// daemon. On GNOME this requires the AppIndicator extension (preinstalled on
// Ubuntu); diagnostics report when no StatusNotifier host is available.
package tray

import (
	"context"
	"fmt"
	"log/slog"
	"sync"

	"fyne.io/systray"

	"github.com/AlexAli29/auricle/internal/branding"
)

// Status is the subset of daemon state the tray renders.
type Status struct {
	DeviceName   string
	Connected    bool
	BatteryLine  string // e.g. "Left 87% · Right 85% · Case 60%"
	NoiseMode    string // off | anc | transparency | adaptive | unknown
	NoiseControl bool   // device supports listening modes
	AdaptiveMode bool
	OffMode      bool
}

// Callbacks connect tray interactions to the daemon.
type Callbacks struct {
	OnQuick     func()            // nil when the optional desktop client is absent
	OnOpen      func()            // "Open …" clicked or icon activated
	OnNoiseMode func(mode string) // listening mode selected
	OnQuit      func()            // "Quit" clicked
}

// Tray owns the systray lifecycle. All methods are safe from any goroutine.
type Tray struct {
	log *slog.Logger
	cb  Callbacks

	mu       sync.Mutex
	renderMu sync.Mutex
	started  bool
	ready    bool
	status   Status

	quickClicks <-chan struct{}
	itemOpen    *systray.MenuItem
	itemStatus  *systray.MenuItem
	itemBattery *systray.MenuItem
	modeItems   map[string]*systray.MenuItem
	itemQuit    *systray.MenuItem
}

// New creates a tray controller (nothing is shown until Run).
func New(log *slog.Logger, cb Callbacks) *Tray {
	return &Tray{log: log, cb: cb, modeItems: make(map[string]*systray.MenuItem)}
}

// Run shows the tray icon and blocks until ctx is cancelled. It may only be
// called once per process (a limitation of the underlying library); toggling
// the tray setting therefore requires a daemon restart, which the UI conveys.
func (t *Tray) Run(ctx context.Context) error {
	t.mu.Lock()
	if t.started {
		t.mu.Unlock()
		return fmt.Errorf("tray already started once in this process")
	}
	t.started = true
	t.mu.Unlock()

	done := make(chan struct{})
	go func() {
		<-ctx.Done()
		systray.Quit()
	}()
	systray.Run(func() { t.onReady(ctx) }, func() { close(done) })
	<-done
	return ctx.Err()
}

func (t *Tray) onReady(ctx context.Context) {
	systray.SetIcon(iconPNG)
	systray.SetTooltip(branding.ProductName)
	systray.SetOnTapped(func() {
		if t.cb.OnOpen != nil {
			t.cb.OnOpen()
		}
	})

	t.mu.Lock()
	t.itemOpen = systray.AddMenuItem("Open "+branding.ProductName, "Show the main window")
	if t.cb.OnQuick != nil {
		t.quickClicks = systray.AddMenuItem("Quick Controls", "Open the compact panel").ClickedCh
	}
	systray.AddSeparator()
	t.itemStatus = systray.AddMenuItem("No earbuds connected", "")
	t.itemStatus.Disable()
	t.itemBattery = systray.AddMenuItem("", "")
	t.itemBattery.Disable()
	t.itemBattery.Hide()
	systray.AddSeparator()
	for _, m := range []struct{ key, label string }{
		{"off", "Noise Control Off"},
		{"transparency", "Transparency"},
		{"adaptive", "Adaptive"},
		{"anc", "Noise Cancellation"},
	} {
		t.modeItems[m.key] = systray.AddMenuItemCheckbox(m.label, "", false)
	}
	systray.AddSeparator()
	t.itemQuit = systray.AddMenuItem("Quit "+branding.ProductName+" Service", "Stop the background service")
	t.ready = true
	status := t.status
	t.mu.Unlock()

	go t.clickLoop(ctx)
	t.render(status)
}

func (t *Tray) clickLoop(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.quickClicks:
			t.cb.OnQuick()
		case <-t.itemOpen.ClickedCh:
			if t.cb.OnOpen != nil {
				t.cb.OnOpen()
			}
		case <-t.modeItems["off"].ClickedCh:
			t.selectMode("off")
		case <-t.modeItems["transparency"].ClickedCh:
			t.selectMode("transparency")
		case <-t.modeItems["adaptive"].ClickedCh:
			t.selectMode("adaptive")
		case <-t.modeItems["anc"].ClickedCh:
			t.selectMode("anc")
		case <-t.itemQuit.ClickedCh:
			if t.cb.OnQuit != nil {
				t.cb.OnQuit()
			}
		}
	}
}

func (t *Tray) selectMode(mode string) {
	if t.cb.OnNoiseMode != nil {
		t.cb.OnNoiseMode(mode)
	}
}

// Update re-renders the tray from fresh daemon state. Rendering is
// serialized and always uses the latest stored status, so two racing
// updates cannot interleave systray calls and display mixed state.
func (t *Tray) Update(s Status) {
	t.mu.Lock()
	t.status = s
	ready := t.ready
	t.mu.Unlock()
	if !ready {
		return
	}
	t.renderMu.Lock()
	defer t.renderMu.Unlock()
	t.mu.Lock()
	latest := t.status
	t.mu.Unlock()
	t.render(latest)
}

func (t *Tray) render(s Status) {
	if !s.Connected {
		t.itemStatus.SetTitle("No earbuds connected")
		t.itemBattery.Hide()
		systray.SetTooltip(branding.ProductName + " — not connected")
	} else {
		t.itemStatus.SetTitle(s.DeviceName)
		if s.BatteryLine != "" {
			t.itemBattery.SetTitle(s.BatteryLine)
			t.itemBattery.Show()
		} else {
			t.itemBattery.Hide()
		}
		systray.SetTooltip(s.DeviceName + "\n" + s.BatteryLine)
	}
	for key, item := range t.modeItems {
		switch {
		case !s.Connected || !s.NoiseControl:
			item.Hide()
		case key == "adaptive" && !s.AdaptiveMode || key == "off" && !s.OffMode:
			item.Hide()
		default:
			item.Show()
			if key == s.NoiseMode {
				item.Check()
			} else {
				item.Uncheck()
			}
		}
	}
}
