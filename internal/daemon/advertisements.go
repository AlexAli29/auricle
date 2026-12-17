package daemon

import (
	"context"
	"time"

	"github.com/AlexAli29/auricle/internal/airpods"
	"github.com/AlexAli29/auricle/internal/ble"
)

const (
	// adSourceIdle is how long a broadcaster must have been quiet before
	// hearing it again counts as "something just happened".
	adSourceIdle = 20 * time.Second

	// adSourceForget bounds the size of the per-device source table.
	adSourceForget = 5 * time.Minute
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

	d.mu.Unlock()
	if moved || fresh {
		// Something physically changed (a lid, a bud). Exact values follow
		// once the accessory has synced internally, so ask repeatedly over
		// the next few seconds rather than once.
		d.scheduleRefreshBurst(target)
	}
}

// matchAdvertisementLocked selects a single connected refresh target. A
// model ID is not an identity, even if both battery percentages happen to
// agree. Never surface any of these data, or wake a disconnected accessory.
func (d *Daemon) matchAdvertisementLocked(ad ble.Advertisement) string {
	var target string
	for key, rt := range d.devices {
		product, ok := airpods.ProductID(rt.bt.Modalias)
		if !ok || product != ad.Model || !rt.bt.Paired || !rt.bt.Connected {
			continue
		}
		if target != "" {
			return ""
		}
		target = key
	}
	return target
}
