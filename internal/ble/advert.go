// Package ble reads Apple "proximity pairing" BLE advertisements, which
// AirPods broadcast several times per second whether or not they are
// connected — including while the case lid is shut.
//
// This is the mechanism Apple devices use for their instant battery cards.
// Only the trailing 16 bytes of the payload are encrypted; the battery
// levels, charging flags and lid byte are in the clear.
//
// Battery resolution here is one nibble (10% steps), so the accessory
// protocol (internal/airpods/aap) remains the source of truth for exact
// values while a device is connected. Advertisements provide instant
// reaction and cover the states AAP cannot report.
package ble

import "fmt"

// AppleCompanyID is Apple's Bluetooth SIG company identifier.
const AppleCompanyID = 0x004C

// typeProximityPairing marks the advertisement carrying accessory state.
const typeProximityPairing = 0x07

// minPayload is the shortest payload holding the cleartext state fields.
const minPayload = 11

// Advertisement is a decoded proximity-pairing payload.
type Advertisement struct {
	// Source identifies the broadcasting BLE device. AirPods rotate their
	// BLE address (roughly every 15 minutes), so this is stable only for a
	// while — long enough to tell two nearby devices of the same model
	// apart, which product ID alone cannot do.
	Source string

	// Model is the Bluetooth product ID (e.g. 0x2027 for AirPods Pro 3),
	// matching the product field of a BlueZ modalias.
	Model uint16

	// Status carries flags including which bud is primary.
	Status byte

	// PodHigh/PodLow are the two bud levels in percent as broadcast, or -1
	// when the bud is not reporting. Use Buds to resolve left/right.
	PodHigh int
	PodLow  int

	// Case is the charging case level in percent, or -1 when unknown
	// (0x0F, which the case reports whenever its lid is shut).
	Case int

	// ChargeBits holds the case byte's flag nibble.
	ChargeBits byte

	// Lid is the raw lid byte: an open/close counter plus state bits.
	Lid byte

	// RSSI is the received signal strength, or 0 when unknown.
	RSSI int16
}

// nibbleLevel converts a 4-bit battery nibble to percent; 0x0F means the
// component is not reporting.
func nibbleLevel(n byte) int {
	n &= 0x0F
	if n > 10 {
		return -1
	}
	return int(n) * 10
}

// Decode parses one Apple manufacturer-data payload. ok is false for any
// payload that is not a usable proximity-pairing advertisement.
func Decode(data []byte, rssi int16) (Advertisement, bool) {
	return DecodeFrom("", data, rssi)
}

// DecodeFrom is Decode with the broadcasting device recorded in Source.
func DecodeFrom(source string, data []byte, rssi int16) (Advertisement, bool) {
	if len(data) < minPayload || data[0] != typeProximityPairing {
		return Advertisement{}, false
	}
	ad := Advertisement{
		Source:  source,
		Model:   uint16(data[3]) | uint16(data[4])<<8,
		Status:  data[5],
		PodHigh: nibbleLevel(data[6] >> 4),
		PodLow:  nibbleLevel(data[6]),
		// The case level lives in the LOW nibble of byte 7; the high
		// nibble carries flags. Verified against hardware: with the case
		// truly at 32% the byte read 0xd3 (low nibble 3 → 30%), and with
		// the lid shut it reads 0x?f — "not reporting". Reading the high
		// nibble instead yields plausible-looking but wrong percentages.
		Case:       nibbleLevel(data[7]),
		ChargeBits: data[7] >> 4,
		Lid:        data[8],
		RSSI:       rssi,
	}
	return ad, true
}

// primaryFlipped reports whether the low nibble holds the LEFT bud.
//
// Bit 0x20 of the status byte selects which physical bud is primary and
// therefore which nibble comes first. Verified against live AirPods Pro 3
// hardware: with the bit clear, the high nibble matched the left bud's AAP
// level and the low nibble matched the right bud's.
func (a Advertisement) primaryFlipped() bool {
	return a.Status&0x20 != 0
}

// Buds returns the left and right levels in percent (-1 when unknown).
func (a Advertisement) Buds() (left, right int) {
	if a.primaryFlipped() {
		return a.PodLow, a.PodHigh
	}
	return a.PodHigh, a.PodLow
}

// StateKey summarizes the fields whose change means the accessory's state
// moved: a lid opened (the case starts reporting), a bud stowed or taken
// out (status flags), or a level step. It drives an immediate refresh of
// exact values over AAP.
//
// The raw lid byte is deliberately excluded: on the hardware observed here
// some of its bits flip several times per second, which would make every
// advertisement look like a state change.
func (a Advertisement) StateKey() string {
	return fmt.Sprintf("%02x:%d:%d:%d", a.Status, a.PodHigh, a.PodLow, a.Case)
}
