package daemon

import (
	"context"
	"time"

	"github.com/AlexAli29/auricle/internal/airpods"
	"github.com/AlexAli29/auricle/internal/ble"
	"github.com/AlexAli29/auricle/internal/ipc"
)

const (
	// adSourceIdle is how long a broadcaster must have been quiet before
	// hearing it again counts as "something just happened".
	adSourceIdle = 20 * time.Second

	// adSourceForget bounds the size of the per-device source table.
	adSourceForget = 5 * time.Minute

	// adCaseFreshness bounds how long a broadcast case level stays usable.
	adCaseFreshness = 30 * time.Second
)

// advertisementLoop turns Apple proximity broadcasts into instant reactions.
//
// AirPods broadcast their state several times per second, connected or not,
// which is how Apple devices notice a lid opening immediately instead of
// waiting for the next poll. Auricle uses those broadcasts ONLY as a signal
// that something changed: the numbers it displays always come from the
// accessory protocol.
//
// That split is deliberate. Broadcasts carry 10% steps rather than exact
// percentages, and they cannot be attributed to a specific pair of earbuds:
// BLE addresses rotate, so a device is identifiable only by the product ID
// in the payload, which every unit of that model shares — and BlueZ keeps
// old device objects around across an address rotation, so even a single
// pair can appear as several broadcasters whose readings disagree. Showing
// those numbers made percentages flicker between values. Using them purely
// as a "look again now" hint needs no attribution at all: the worst a
// spurious hint can do is cost one small refresh frame.
func (d *Daemon) advertisementLoop(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case ad, ok := <-d.ble.Events():
			if !ok {
				return
			}
			d.applyAdvertisement(ad)
		}
	}
}

func (d *Daemon) applyAdvertisement(ad ble.Advertisement) {
	key := ad.StateKey()

	d.mu.Lock()
	target := d.matchAdvertisementLocked(ad)
	if target == "" {
		d.mu.Unlock()
		return
	}
	rt := d.devices[target]

	// Two independent hints that something physically happened:
	//
	//  1. The payload changed (a level stepped, a wear flag flipped).
	//  2. A broadcaster we have not heard from appeared. Opening a lid makes
	//     AirPods start advertising from a FRESH random address, and that
	//     happens seconds before the sleeping bud wakes up and reports over
	//     the control channel — measured here at 3–6 s earlier. Because the
	//     payload from the new address can be byte-identical to the old
	//     one, watching only for content changes misses the lid entirely.
	now := time.Now()
	fresh := false
	if last, seen := rt.adSources[ad.Source]; !seen || now.Sub(last) > adSourceIdle {
		fresh = true
	}
	rt.adSources[ad.Source] = now
	for src, at := range rt.adSources {
		if now.Sub(at) > adSourceForget {
			delete(rt.adSources, src)
		}
	}
	moved := rt.adStateKey != "" && rt.adStateKey != key
	rt.adStateKey = key

	// A broadcast case level is usable only once this broadcaster has
	// proved it is describing THIS pair: its bud levels must match what
	// the accessory protocol reports. That check is cheap and reliable
	// (bud levels are exact to 10% and change constantly), and it rules
	// out other Apple hardware of the same model.
	caseChanged := false
	if ad.Case >= 0 && budsCorroborate(ad, rt.battery) {
		if rt.adCase != ad.Case {
			caseChanged = true
		}
		rt.adCase, rt.adCaseAt = ad.Case, now
	}
	d.mu.Unlock()

	if caseChanged {
		d.broadcastState()
	}
	if moved || fresh {
		// Something physically changed (a lid, a bud). Exact values follow
		// once the accessory has synced internally, so ask repeatedly over
		// the next few seconds rather than once.
		d.scheduleRefreshBurst(target)
	}
}

// matchAdvertisementLocked resolves a broadcast to a tracked device by
// product ID. Caller must hold d.mu.
func (d *Daemon) matchAdvertisementLocked(ad ble.Advertisement) string {
	var candidates []string
	for key, rt := range d.devices {
		product, ok := airpods.ProductID(rt.bt.Modalias)
		if !ok || product != ad.Model {
			continue
		}
		if rt.bt.Connected {
			return key
		}
		candidates = append(candidates, key)
	}
	if len(candidates) == 1 {
		return candidates[0]
	}
	return ""
}

// budsCorroborate reports whether a broadcast's bud levels match the exact
// levels the accessory protocol is reporting, which identifies it as this
// pair. At least one bud must be comparable, and every comparable one must
// agree.
func budsCorroborate(ad ble.Advertisement, b ipc.BatteryState) bool {
	left, right := ad.Buds()
	checked := 0
	for _, pair := range []struct {
		exact ipc.ComponentBattery
		adv   int
	}{{b.Left, left}, {b.Right, right}} {
		if !pair.exact.Present || pair.exact.Level < 0 || pair.adv < 0 {
			continue
		}
		checked++
		// Broadcasts carry 10% steps; accept truncation or rounding.
		truncated := (pair.exact.Level / 10) * 10
		nearest := min(((pair.exact.Level+5)/10)*10, 100)
		if pair.adv != truncated && pair.adv != nearest {
			return false
		}
	}
	return checked > 0
}

// caseFromBroadcast returns a case level learned from broadcasts when the
// accessory protocol has none, and whether one is available. Broadcasts are
// only 10% accurate, so an exact level already on file is preferred and a
// coarse reading that agrees with it is not allowed to overwrite it.
func caseFromBroadcast(rt *deviceRuntime) (int, bool) {
	if rt.adCase < 0 || time.Since(rt.adCaseAt) > adCaseFreshness {
		return 0, false
	}
	if prev := rt.battery.Case.Level; prev >= 0 {
		truncated := (prev / 10) * 10
		nearest := min(((prev+5)/10)*10, 100)
		if rt.adCase == truncated || rt.adCase == nearest {
			return prev, true
		}
	}
	return rt.adCase, true
}

// attributeSides names the earbud that is out of the case and the one
// inside it.
//
// The accessory protocol reports placement as primary/secondary and never
// names a side, but it does report each side's battery separately — and a
// bud sitting in a closed case stops reporting. That silence is the signal.
// When both are awake (an open case keeps them alive) the charging flag
// distinguishes them; when neither signal is available the answer is
// unknown and the caller keeps whatever it already knew.
// sidesApply reports whether naming a worn and a stowed bud is meaningful
// at all: it only is when exactly one bud is in the case. With both worn or
// both stowed there is no such pair, and a stale answer would claim a bud
// is in the case when it is in an ear.
func sidesApply(ear ipc.EarState) bool {
	stowed := 0
	worn := 0
	for _, p := range []string{ear.Primary, ear.Secondary} {
		switch p {
		case "in_case", "disconnected":
			stowed++
		case "in_ear", "out_of_ear":
			worn++
		}
	}
	return stowed == 1 && worn == 1
}

func attributeSides(b ipc.BatteryState) (worn, stowed string) {
	leftAwake := b.Left.Present && b.Left.Level >= 0
	rightAwake := b.Right.Present && b.Right.Level >= 0
	switch {
	case leftAwake && !rightAwake:
		return "left", "right"
	case rightAwake && !leftAwake:
		return "right", "left"
	}
	if leftAwake && rightAwake && b.Left.Charging != b.Right.Charging {
		if b.Left.Charging {
			return "right", "left"
		}
		return "left", "right"
	}
	return "", ""
}
