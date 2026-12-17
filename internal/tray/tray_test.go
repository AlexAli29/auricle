package tray

import (
	"context"
	"testing"
	"time"

	"fyne.io/systray"
)

func TestQuickControlsAreOptionalAndSeparateFromOpen(t *testing.T) {
	for _, installed := range []bool{false, true} {
		ctx, cancel := context.WithCancel(t.Context())
		actions := make(chan string, 2)
		tstate := New(nil, Callbacks{OnOpen: func() { actions <- "open" }})
		tstate.itemOpen = &systray.MenuItem{ClickedCh: make(chan struct{}, 1)}
		tstate.itemQuit = &systray.MenuItem{}
		for _, mode := range []string{"off", "transparency", "adaptive", "anc"} {
			tstate.modeItems[mode] = &systray.MenuItem{}
		}
		check := func(action string) {
			t.Helper()
			select {
			case got := <-actions:
				if got != action {
					t.Fatalf("got %s, want %s", got, action)
				}
			case <-time.After(time.Second):
				t.Fatal("click timed out")
			}
		}
		if installed {
			quick := make(chan struct{}, 1)
			tstate.quickClicks = quick
			tstate.cb.OnQuick = func() { actions <- "quick" }
			quick <- struct{}{}
		}
		go tstate.clickLoop(ctx)
		if installed {
			check("quick")
		}
		tstate.itemOpen.ClickedCh <- struct{}{}
		check("open")
		cancel()
	}
}
