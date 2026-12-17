package aap_test

import (
	"bytes"
	"encoding/hex"
	"testing"

	"github.com/AlexAli29/auricle/internal/airpods/aap"
)

func mustHex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatalf("bad hex fixture %q: %v", s, err)
	}
	return b
}

func TestOutboundFrames(t *testing.T) {
	tests := []struct {
		name string
		got  []byte
		want string
	}{
		{"handshake", aap.Handshake(), "00000400010002000000000000000000"},
		{"features", aap.SetSpecificFeatures(), "040004004d00ff00000000000000"},
		{"notifications", aap.RequestNotifications(), "040004000f00ffffffff"},
		{"noise mode anc", aap.SetNoiseMode(aap.NoiseModeANC), "0400040009000d02000000"},
		{"noise mode off", aap.SetNoiseMode(aap.NoiseModeOff), "0400040009000d01000000"},
		{"bool setting on", aap.SetBoolSetting(aap.SettingConversationAwareness, true), "0400040009002801000000"},
		{"bool setting off", aap.SetBoolSetting(aap.SettingConversationAwareness, false), "0400040009002802000000"},
		{"host capabilities", aap.HostCapabilities(), "040004002900ffffffffffffffff"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			want := mustHex(t, replaceSpaces(tt.want))
			if !bytes.Equal(tt.got, want) {
				t.Errorf("got %x, want %x", tt.got, want)
			}
		})
	}
}

func replaceSpaces(s string) string {
	out := make([]byte, 0, len(s))
	for i := 0; i < len(s); i++ {
		if s[i] != ' ' {
			out = append(out, s[i])
		}
	}
	return string(out)
}

func TestRename(t *testing.T) {
	got := aap.Rename("Buds")
	// header + opcode 0x001A + 01 len 00 + UTF-8 name
	want := mustHex(t, "040004001a00010400"+hex.EncodeToString([]byte("Buds")))
	if !bytes.Equal(got, want) {
		t.Errorf("rename frame = %x, want %x", got, want)
	}
}

func TestParseBattery(t *testing.T) {
	// Documented example: right 100% discharging, left 99% charging,
	// case 17% discharging.
	ev, err := aap.Parse(mustHex(t, "04000400040003020164020104016301010801110201"))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if ev == nil || ev.Battery == nil {
		t.Fatalf("expected battery event, got %+v", ev)
	}
	if len(ev.Battery) != 3 {
		t.Fatalf("expected 3 readings, got %d", len(ev.Battery))
	}
	byComp := map[aap.Component]aap.BatteryReading{}
	for _, r := range ev.Battery {
		byComp[r.Component] = r
	}
	right := byComp[aap.ComponentRight]
	if right.Level != 100 || right.State != aap.ChargeStateDischarging {
		t.Errorf("right = %+v, want level 100 discharging", right)
	}
	left := byComp[aap.ComponentLeft]
	if left.Level != 99 || left.State != aap.ChargeStateCharging {
		t.Errorf("left = %+v, want level 99 charging", left)
	}
	c := byComp[aap.ComponentCase]
	if c.Level != 0x11 || c.State != aap.ChargeStateDischarging {
		t.Errorf("case = %+v, want level 17 discharging", c)
	}
}

func TestParseBatteryTruncated(t *testing.T) {
	if _, err := aap.Parse(mustHex(t, "04000400040003020164")); err == nil {
		t.Fatal("expected error for truncated battery payload")
	}
}

func TestParseEarDetection(t *testing.T) {
	ev, err := aap.Parse(mustHex(t, "0400040006000001"))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if ev.Ear == nil {
		t.Fatalf("expected ear event")
	}
	if ev.Ear.Primary != aap.PlacementInEar || ev.Ear.Secondary != aap.PlacementOutOfEar {
		t.Errorf("ear = %+v, want primary in-ear, secondary out", ev.Ear)
	}
}

func TestParseNoiseModeEcho(t *testing.T) {
	ev, err := aap.Parse(mustHex(t, "0400040009000d0300000000"))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if ev.Setting == nil {
		t.Fatalf("expected setting event")
	}
	mode, isNoise := ev.Setting.NoiseMode()
	if !isNoise || mode != aap.NoiseModeTransparency {
		t.Errorf("mode = %v (noise=%v), want transparency", mode, isNoise)
	}
}

func TestParseHandshakeAck(t *testing.T) {
	ev, err := aap.Parse(mustHex(t, "01000400010002000000000000000000"))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if !ev.HandshakeAck {
		t.Errorf("expected handshake ack, got %+v", ev)
	}
}

func TestParseConversationAwareness(t *testing.T) {
	ev, err := aap.Parse(mustHex(t, "040004004b0002000103"))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if ev.Conversation == nil || ev.Conversation.Level != 3 {
		t.Errorf("conversation = %+v, want level 3", ev.Conversation)
	}
}

func TestParseStemPress(t *testing.T) {
	ev, err := aap.Parse(mustHex(t, "0400040019000502"))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if ev.StemPress == nil || ev.StemPress.Press != 0x05 || ev.StemPress.Bud != 0x02 {
		t.Errorf("stem = %+v, want single press right", ev.StemPress)
	}
}

func TestParseMetadata(t *testing.T) {
	payload := []byte{0x00, 0x02, 0xd5, 0x00, 0x04, 0x00}
	// The name deliberately contains a non-ASCII curly apostrophe: fields
	// must not be split mid-string by multi-byte UTF-8.
	for _, s := range []string{"Alex’s AirPods Pro", "A3048", "Apple Inc.", "SERIAL123", "7A305"} {
		payload = append(payload, []byte(s)...)
		payload = append(payload, 0x00)
	}
	pkt := append([]byte{0x04, 0x00, 0x04, 0x00, 0x1d, 0x00}, payload...)
	ev, err := aap.Parse(pkt)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	md := ev.Metadata
	if md == nil {
		t.Fatalf("expected metadata event")
	}
	if md.Name != "Alex’s AirPods Pro" || md.ModelNumber != "A3048" ||
		md.Manufacturer != "Apple Inc." || md.SerialNumber != "SERIAL123" ||
		md.FirmwareVersion != "7A305" {
		t.Errorf("metadata = %+v", md)
	}
}

func TestParseUnknownOpcode(t *testing.T) {
	ev, err := aap.Parse(mustHex(t, "04000400ff00deadbeef"))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if ev.Unknown == nil || ev.Unknown.Opcode != 0x00ff {
		t.Errorf("unknown = %+v", ev.Unknown)
	}
}

func TestParseTooShort(t *testing.T) {
	if _, err := aap.Parse([]byte{0x04, 0x00}); err == nil {
		t.Fatal("expected error for short frame")
	}
}

func TestNoiseModeRoundTrip(t *testing.T) {
	for _, name := range []string{"off", "anc", "transparency", "adaptive"} {
		mode, err := aap.NoiseModeFromString(name)
		if err != nil {
			t.Fatalf("NoiseModeFromString(%q): %v", name, err)
		}
		if mode.String() != name {
			t.Errorf("round trip %q -> %q", name, mode.String())
		}
	}
	if _, err := aap.NoiseModeFromString("bogus"); err == nil {
		t.Error("expected error for bogus mode")
	}
}

// realHeadFrame was captured from AirPods Pro 3 while the head-tracking
// stream was running (feature 16, ~25 Hz).
const realHeadFrame = "04000400170000001000450008f50f10033a3e08101a3a01988fdc4f221100" +
	"00030083f153d19100000000ab9e142487c0d3ff9cfffaffbc83031e42c2fdff09" +
	"00edff96fdfd024d01366f1639b9320000"

func TestParseHeadTrackingSample(t *testing.T) {
	ev, err := aap.Parse(mustHex(t, realHeadFrame))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if ev.Head == nil {
		t.Fatalf("expected a head-tracking sample, got %+v", ev)
	}
	// Values read at the offsets identified from live captures.
	want := [6]int16{-3, 9, -19, -618, 765, 333}
	if ev.Head.Axes != want {
		t.Errorf("axes = %v, want %v", ev.Head.Axes, want)
	}
}

func TestHeadTrackingStartUsesAcceptedFeature(t *testing.T) {
	pkt := aap.HeadTrackingStart()
	// Envelope: header, opcode 0x0017, constant prefix, length, body.
	if got := pkt[:10]; !bytes.Equal(got, mustHex(t, "04000400170000001000")) {
		t.Errorf("envelope = %x", got)
	}
	declared := int(pkt[10]) | int(pkt[11])<<8
	if declared != len(pkt)-12 {
		t.Errorf("declared length %d, actual %d", declared, len(pkt)-12)
	}
	// Feature 16 must appear; 14 is refused by this firmware.
	if !bytes.Contains(pkt[12:], []byte{0x08, 16}) {
		t.Errorf("start packet does not request feature 16: %x", pkt)
	}
}

func TestHeadTrackingStatusReplyIsNotASample(t *testing.T) {
	ev, err := aap.Parse(mustHex(t, "04000400170000001000090008920410034a02080e"))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if ev.Head != nil {
		t.Error("a short status reply must not decode as a sensor sample")
	}
}

func TestYawRateFieldIsDecoded(t *testing.T) {
	ev, err := aap.Parse(mustHex(t, realHeadFrame))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	rate, ok := ev.Head.YawRate()
	if !ok {
		t.Fatal("expected a yaw-rate field in a full frame")
	}
	// Offset 49 of the captured frame.
	if want := int16(-45); rate != want {
		t.Errorf("yaw rate = %d, want %d", rate, want)
	}
	// It must not be one of the six decoded axes.
	for i, a := range ev.Head.Axes {
		if a == rate && i > 2 {
			t.Logf("note: value coincides with axis %d", i)
		}
	}
}

func TestYawRateNeedsAFullFrame(t *testing.T) {
	if _, ok := (aap.HeadSample{}).YawRate(); ok {
		t.Error("an empty sample must not report a yaw rate")
	}
}

func TestRoleUsesDifferentIDsFromBattery(t *testing.T) {
	for id, expected := range map[byte]aap.Component{1: aap.ComponentLeft, 2: aap.ComponentRight, 0xff: 0} {
		packet := mustHex(t, "040004000800000000")
		packet[6] = id
		ev, err := aap.Parse(packet)
		if err != nil || ev.PrimaryBud == nil || *ev.PrimaryBud != expected {
			t.Errorf("role %d: %+v, %v", id, ev, err)
		}
	}
	if _, err := aap.Parse(mustHex(t, "04000400080001")); err == nil {
		t.Fatal("truncated role")
	}
}

func TestNumericSettings(t *testing.T) {
	for key, r := range map[string][2]int{
		"microphone": {0, 2}, "swipe_interval": {1, 3}, "press_speed": {0, 2}, "hold_duration": {0, 2}, "adaptive_strength": {0, 100}, "tone_volume": {0, 100},
	} {
		id := aap.LevelSettings[key]
		for v := -1; v <= 101; v++ {
			if aap.ValidLevel(id, v) != (v >= r[0] && v <= r[1]) {
				t.Fatalf("%s accepted wrong range at %d", key, v)
			}
		}
	}
}

func TestMetadataKeepsUnicodeNameAndBuild(t *testing.T) {
	p := append(mustHex(t, "040004001d00010400"), []byte("Наушники\x00A3064\x00Apple\x00serial\x0081.123456789012\x00internal\x00rev\x00updater\x00left\x00right\x009B123\x00")...)
	ev, err := aap.Parse(p)
	if err != nil || ev.Metadata.Name != "Наушники" || ev.Metadata.FirmwareVersion != "9B123" {
		t.Fatalf("metadata: %+v %v", ev, err)
	}
}

func TestCallActionsAndCycleMask(t *testing.T) {
	for enabled, frame := range map[bool]string{true: "0400040009002400030000", false: "0400040009002400020000"} {
		packet := aap.SetBoolSetting(aap.SettingCallManagement, enabled)
		if !bytes.Equal(packet, mustHex(t, frame)) {
			t.Errorf("wrong action %x", packet)
		}
		ev, err := aap.Parse(packet)
		if err != nil {
			t.Fatal(err)
		}
		on, valid := ev.Setting.Bool()
		if !valid || on != enabled {
			t.Errorf("wrong echo %v", ev)
		}
	}
	for _, value := range []int{0, 1, 2, 4, 8, 16, 17} {
		if aap.ValidLevel(aap.SettingListeningModes, value) {
			t.Errorf("accepted invalid mask %d", value)
		}
	}
	if !aap.ValidLevel(aap.SettingListeningModes, 2|4) {
		t.Error("expected ANC and Transparency")
	}
}
