package daemon

import (
	"cmp"

	"github.com/AlexAli29/auricle/internal/airpods/aap"
	"github.com/AlexAli29/auricle/internal/ipc"
)

// A missing battery can mean sleep, a partial update or a flat bud. Only
// use charging as evidence if a single frame reports both buds explicitly.
func chargingSide(readings []aap.BatteryReading) string {
	var left, right aap.ChargeState
	for _, r := range readings {
		if r.Level < 0 {
			continue
		}
		switch r.Component {
		case aap.ComponentLeft:
			left = r.State
		case aap.ComponentRight:
			right = r.State
		}
	}
	if left == aap.ChargeStateCharging && right == aap.ChargeStateDischarging {
		return "left"
	}
	if right == aap.ChargeStateCharging && left == aap.ChargeStateDischarging {
		return "right"
	}
	return ""
}

// placement resolves a snapshot without altering the original role order.
// A disconnected bud is not necessarily stowed.
func (rt *deviceRuntime) placement() (ear ipc.EarState, worn, stowed string) {
	ear = rt.ear
	ear.PrimarySide = cmp.Or(rt.primarySide, "unknown")
	ear.Left, ear.Right = "unknown", "unknown"
	out := func(p string) bool { return p == "in_ear" || p == "out_of_ear" }
	switch {
	case ear.Primary == ear.Secondary || rt.primarySide == "left":
		ear.Left, ear.Right = ear.Primary, ear.Secondary
	case rt.primarySide == "right":
		ear.Left, ear.Right = ear.Secondary, ear.Primary
	case ear.Primary == "in_case" && out(ear.Secondary) || ear.Secondary == "in_case" && out(ear.Primary):
		loose := ear.Primary
		if loose == "in_case" {
			loose = ear.Secondary
		}
		switch rt.chargingSide {
		case "left":
			ear.Left, ear.Right = "in_case", loose
		case "right":
			ear.Left, ear.Right = loose, "in_case"
		}
	}
	if ear.Left == "in_case" && out(ear.Right) {
		return ear, "right", "left"
	}
	if ear.Right == "in_case" && out(ear.Left) {
		return ear, "left", "right"
	}
	return ear, "", ""
}
