package ble_test

import (
	"encoding/hex"
	"testing"

	"github.com/AlexAli29/auricle/internal/ble"
)

// Captured from live AirPods Pro 3 hardware alongside the exact levels the
// accessory protocol reported at the same moment.
const (
	// left 100%, right 92%, case not reporting (lid shut).
	realPro3 = "07190127200ba98f110005ea993db82d1052cfcb6236bada4f6382"

	// Lid open: left 96%, right 78%, case 32%.
	realPro3LidOpen = "07190127205397d3510005"

	// Lid shut: left 96% (worn), right asleep, case not reporting.
	realPro3LidShut = "071901272022f98f120005"
)

func decodeHex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatalf("bad fixture: %v", err)
	}
	return b
}

func TestDecodeRealAdvertisement(t *testing.T) {
	ad, ok := ble.Decode(decodeHex(t, realPro3), -55)
	if !ok {
		t.Fatal("expected a usable advertisement")
	}
	if ad.Model != 0x2027 {
		t.Errorf("model = %#04x, want 0x2027", ad.Model)
	}
	left, right := ad.Buds()
	if left != 100 {
		t.Errorf("left = %d, want 100", left)
	}
	if right != 90 { // AAP reported 92%; advertisements are 10% steps
		t.Errorf("right = %d, want 90", right)
	}
	if ad.Case != -1 {
		t.Errorf("case = %d, want -1 (lid shut, not reporting)", ad.Case)
	}
	if ad.RSSI != -55 {
		t.Errorf("rssi = %d, want -55", ad.RSSI)
	}
}

// TestDecodeAgainstKnownLevels pins the byte layout to hardware readings:
// the case level is the LOW nibble of byte 7, and the primary-bud flag in
// the status byte decides which nibble of byte 6 is the left bud.
func TestDecodeAgainstKnownLevels(t *testing.T) {
	tests := []struct {
		name                     string
		payload                  string
		wantLeft, wantRight, box int
	}{
		{"lid open", realPro3LidOpen, 90, 70, 30}, // truth 96 / 78 / 32
		{"lid shut", realPro3LidShut, 90, -1, -1}, // truth 96 / asleep / n-a
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ad, ok := ble.Decode(decodeHex(t, tt.payload), 0)
			if !ok {
				t.Fatal("decode failed")
			}
			left, right := ad.Buds()
			if left != tt.wantLeft || right != tt.wantRight {
				t.Errorf("buds = %d/%d, want %d/%d",
					left, right, tt.wantLeft, tt.wantRight)
			}
			if ad.Case != tt.box {
				t.Errorf("case = %d, want %d", ad.Case, tt.box)
			}
		})
	}
}

func TestDecodeRejectsNonProximity(t *testing.T) {
	// Type 0x10 (nearby info) and truncated payloads must be ignored.
	for _, fixture := range []string{"1005112233445566", "0719", ""} {
		if _, ok := ble.Decode(decodeHex(t, fixture), 0); ok {
			t.Errorf("expected %q to be rejected", fixture)
		}
	}
}

func TestBudsFlip(t *testing.T) {
	raw := decodeHex(t, realPro3)
	raw[5] |= 0x20 // mark the other bud primary
	ad, ok := ble.Decode(raw, 0)
	if !ok {
		t.Fatal("decode failed")
	}
	left, right := ad.Buds()
	if left != 90 || right != 100 {
		t.Errorf("flipped buds = %d/%d, want 90/100", left, right)
	}
}

func TestUnknownNibbles(t *testing.T) {
	raw := decodeHex(t, realPro3)
	raw[6] = 0xFF // both buds not reporting
	raw[7] = 0x0F // case not reporting (level is the LOW nibble)
	ad, ok := ble.Decode(raw, 0)
	if !ok {
		t.Fatal("decode failed")
	}
	left, right := ad.Buds()
	if left != -1 || right != -1 || ad.Case != -1 {
		t.Errorf("expected all unknown, got %d/%d case=%d", left, right, ad.Case)
	}
}

func TestStateKeyTracksRealChanges(t *testing.T) {
	raw := decodeHex(t, realPro3)
	base, _ := ble.Decode(raw, 0)

	// The case starting to report (lid opened) must register.
	opened := decodeHex(t, realPro3)
	opened[7] = (opened[7] & 0xF0) | 0x03
	if ad, _ := ble.Decode(opened, 0); ad.StateKey() == base.StateKey() {
		t.Error("state key must change when the case stops/starts reporting")
	}

	// Wear/primary flags live in the status byte.
	status := decodeHex(t, realPro3)
	status[5] ^= 0x02
	if ad, _ := ble.Decode(status, 0); ad.StateKey() == base.StateKey() {
		t.Error("state key must change when status flags change")
	}

	// The raw lid byte alone must NOT: some of its bits flip constantly.
	lid := decodeHex(t, realPro3)
	lid[8] ^= 0x08
	if ad, _ := ble.Decode(lid, 0); ad.StateKey() != base.StateKey() {
		t.Error("state key must ignore the noisy lid byte")
	}
}

func TestSourceIsRecorded(t *testing.T) {
	ad, ok := ble.DecodeFrom("/org/bluez/hci0/dev_AA", decodeHex(t, realPro3), 0)
	if !ok || ad.Source != "/org/bluez/hci0/dev_AA" {
		t.Errorf("source = %q, want the device path", ad.Source)
	}
}
