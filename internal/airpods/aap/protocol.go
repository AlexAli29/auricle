// Package aap implements the accessory control protocol AirPods expose over
// L2CAP PSM 0x1001 ("AAP"/"AACP"). Packet formats follow public
// reverse-engineering documentation (see docs/PROTOCOL.md); this is an
// original implementation.
//
// This file is pure encoding/decoding — no I/O — so it is fully unit-testable.
package aap

import (
	"bytes"
	"encoding/hex"
	"fmt"
	"unicode"
	"unicode/utf8"
)

// PSM is the L2CAP protocol/service multiplexer of the AAP control channel.
const PSM = 0x1001

// header is the fixed prefix of every AAP frame except the handshake pair.
var header = []byte{0x04, 0x00, 0x04, 0x00}

// handshakeAck is the prefix of the accessory's reply to the handshake.
var handshakeAck = []byte{0x01, 0x00, 0x04, 0x00}

// Opcodes (little-endian uint16 following the header).
const (
	opBattery       = 0x0004
	opEarDetection  = 0x0006
	opBudRole       = 0x0008
	opSettings      = 0x0009
	opNotifications = 0x000F
	opHeadTracking  = 0x0017
	opStemPress     = 0x0019
	opRename        = 0x001A
	opMetadata      = 0x001D
	opConversation  = 0x004B
	opFeatures      = 0x004D
)

// Settings identifiers (first payload byte of an opSettings frame). Booleans
// use 0x01 = enabled, 0x02 = disabled.
const (
	SettingListeningModes        = 0x1A
	SettingCallManagement        = 0x24
	SettingSleepDetection        = 0x35
	SettingOptimizedCharging     = 0x3B
	SettingMicMode               = 0x01
	SettingPressSpeed            = 0x17
	SettingHoldDuration          = 0x18
	SettingSwipeInterval         = 0x23
	SettingAllowOff              = 0x34
	SettingEarDetection          = 0x0A
	SettingNoiseMode             = 0x0D
	SettingOneBudANC             = 0x1B
	SettingVolumeSwipe           = 0x25
	SettingAdaptiveVolume        = 0x26
	SettingConversationAwareness = 0x28
	SettingChimeVolume           = 0x1F
	SettingAdaptiveStrength      = 0x2E
)

// LevelSettings maps wire names to identifiers for numeric settings.
//
// Only settings the accessory reports back are listed: a control whose
// value cannot be read would have to display a guess.
var LevelSettings = map[string]byte{
	"listening_modes":   SettingListeningModes,
	"tone_volume":       SettingChimeVolume,
	"adaptive_strength": SettingAdaptiveStrength,
	"microphone":        SettingMicMode,
	"press_speed":       SettingPressSpeed,
	"hold_duration":     SettingHoldDuration,
	"swipe_interval":    SettingSwipeInterval,
}

// ValidLevel rejects reserved enum values on both reads and writes.
func ValidLevel(id byte, value int) bool {
	switch id {
	case SettingListeningModes:
		// At least two modes are required to cycle between them.
		return value > 0 && value <= 15 && value&(value-1) != 0
	case SettingMicMode, SettingPressSpeed, SettingHoldDuration:
		return value >= 0 && value <= 2
	case SettingSwipeInterval:
		return value >= 1 && value <= 3
	case SettingChimeVolume, SettingAdaptiveStrength:
		return value >= 0 && value <= 100
	default:
		return false
	}
}

// LevelSettingName returns the wire name for a level identifier.
func LevelSettingName(identifier byte) (string, bool) {
	for name, id := range LevelSettings {
		if id == identifier {
			return name, true
		}
	}
	return "", false
}

// BoolOn and BoolOff are the AAP encodings for boolean settings.
const (
	BoolOn  = 0x01
	BoolOff = 0x02
)

// BoolSettings maps stable wire names (used over IPC) to the accessory's
// identifiers for the on/off settings worth exposing. Only settings the
// accessory actually reports are ever shown, so a model lacking one simply
// never appears.
var BoolSettings = map[string]byte{
	"sleep_detection":        SettingSleepDetection,
	"optimized_charging":     SettingOptimizedCharging,
	"mute_on_single_press":   SettingCallManagement,
	"allow_off":              SettingAllowOff,
	"ear_detection":          SettingEarDetection,
	"one_bud_anc":            SettingOneBudANC,
	"volume_swipe":           SettingVolumeSwipe,
	"adaptive_volume":        SettingAdaptiveVolume,
	"conversation_awareness": SettingConversationAwareness,
}

// BoolSettingName returns the wire name for an identifier.
func BoolSettingName(identifier byte) (string, bool) {
	for name, id := range BoolSettings {
		if id == identifier {
			return name, true
		}
	}
	return "", false
}

// NoiseMode is the active listening (noise-management) state.
type NoiseMode byte

const (
	NoiseModeUnknown      NoiseMode = 0
	NoiseModeOff          NoiseMode = 1
	NoiseModeANC          NoiseMode = 2
	NoiseModeTransparency NoiseMode = 3
	NoiseModeAdaptive     NoiseMode = 4
)

// String returns the IPC wire name of the mode.
func (m NoiseMode) String() string {
	switch m {
	case NoiseModeOff:
		return "off"
	case NoiseModeANC:
		return "anc"
	case NoiseModeTransparency:
		return "transparency"
	case NoiseModeAdaptive:
		return "adaptive"
	default:
		return "unknown"
	}
}

// NoiseModeFromString parses an IPC wire name.
func NoiseModeFromString(s string) (NoiseMode, error) {
	switch s {
	case "off":
		return NoiseModeOff, nil
	case "anc":
		return NoiseModeANC, nil
	case "transparency":
		return NoiseModeTransparency, nil
	case "adaptive":
		return NoiseModeAdaptive, nil
	default:
		return NoiseModeUnknown, fmt.Errorf("unknown noise mode %q", s)
	}
}

// Component identifies a battery-bearing part.
type Component byte

const (
	// ComponentHeadset is used by single-battery models (e.g. AirPods Max).
	ComponentHeadset Component = 0x01
	ComponentRight   Component = 0x02
	ComponentLeft    Component = 0x04
	ComponentCase    Component = 0x08
)

// ChargeState is a component's charging status.
type ChargeState byte

const (
	ChargeStateUnknown      ChargeState = 0x00
	ChargeStateCharging     ChargeState = 0x01
	ChargeStateDischarging  ChargeState = 0x02
	ChargeStateDisconnected ChargeState = 0x04
)

// BatteryReading is one component's state from a battery notification.
type BatteryReading struct {
	Component Component
	Level     int // 0–100; -1 unknown
	State     ChargeState
}

// EarPlacement is one bud's position. The protocol reports the primary bud
// first; left/right attribution is not carried in the packet.
type EarPlacement byte

const (
	PlacementInEar        EarPlacement = 0x00
	PlacementOutOfEar     EarPlacement = 0x01
	PlacementInCase       EarPlacement = 0x02
	PlacementDisconnected EarPlacement = 0x03
)

// String returns the IPC wire name of the placement.
func (p EarPlacement) String() string {
	switch p {
	case PlacementInEar:
		return "in_ear"
	case PlacementOutOfEar:
		return "out_of_ear"
	case PlacementInCase:
		return "in_case"
	case PlacementDisconnected:
		return "disconnected"
	default:
		return "unknown"
	}
}

// Event is a decoded inbound AAP message. Exactly one field is non-zero.
type Event struct {
	Head         *HeadSample
	HandshakeAck bool
	Battery      []BatteryReading
	Ear          *EarEvent
	PrimaryBud   *Component
	Setting      *SettingEvent
	Conversation *ConversationEvent
	Metadata     *Metadata
	StemPress    *StemPressEvent
	Unknown      *UnknownEvent
}

// EarEvent reports bud placement, primary bud first.
type EarEvent struct {
	Primary   EarPlacement
	Secondary EarPlacement
}

// SettingEvent reports a device-side value from a subscription or echo.
// Call management is normalized to mute-on-single-press.
type SettingEvent struct {
	Identifier byte
	Value      byte
}

// Bool interprets the event's value as a boolean setting (0x01 enabled,
// 0x02 disabled); ok is false for any other value.
func (e SettingEvent) Bool() (enabled, ok bool) {
	switch e.Value {
	case BoolOn:
		return true, true
	case BoolOff:
		return false, true
	default:
		return false, false
	}
}

// NoiseMode interprets the event as a listening-mode report; ok is false for
// other identifiers or out-of-range values.
func (e SettingEvent) NoiseMode() (NoiseMode, bool) {
	if e.Identifier != SettingNoiseMode {
		return NoiseModeUnknown, false
	}
	m := NoiseMode(e.Value)
	if m < NoiseModeOff || m > NoiseModeAdaptive {
		return NoiseModeUnknown, false
	}
	return m, true
}

// ConversationEvent reports conversation-awareness speech level changes.
type ConversationEvent struct {
	Level byte
}

// Metadata carries device identity strings sent unsolicited after connection.
type Metadata struct {
	Name            string
	ModelNumber     string
	Manufacturer    string
	SerialNumber    string
	FirmwareVersion string
}

// StemPressEvent reports a stem gesture.
type StemPressEvent struct {
	Press byte // 0x05 single, 0x06 double, 0x07 triple, 0x08 long
	Bud   byte // 0x01 left, 0x02 right
}

// UnknownEvent preserves unrecognized frames for debug logging.
type UnknownEvent struct {
	Opcode  uint16
	Payload []byte
}

// --- Outbound frames ---

// Handshake must be sent first after connecting; the accessory ignores
// everything until it arrives. Note the distinct 00 00 prefix.
func Handshake() []byte {
	return []byte{0x00, 0x00, 0x04, 0x00, 0x01, 0x00, 0x02, 0x00,
		0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00}
}

// SetSpecificFeatures unlocks OS-gated features (adaptive mode acceptance,
// conversation awareness during playback). 0xFF enables everything.
func SetSpecificFeatures() []byte {
	return frame(opFeatures, []byte{0xFF, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00})
}

// RequestNotifications subscribes to state notifications (battery, ear
// detection, settings). Safe to re-send at any time; the accessory answers
// with a burst of current state.
func RequestNotifications() []byte {
	return frame(opNotifications, []byte{0xFF, 0xFF, 0xFF, 0xFF})
}

// HostCapabilities advertises full host capability flags (opcode 0x29), as
// Apple hosts do during session setup.
func HostCapabilities() []byte {
	return frame(0x0029, []byte{0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF})
}

// SetNoiseMode builds the control command that switches listening modes.
func SetNoiseMode(mode NoiseMode) []byte {
	return ControlCommand(SettingNoiseMode, byte(mode))
}

// SetBoolSetting builds a boolean control command (0x01 on / 0x02 off).
func SetBoolSetting(identifier byte, enabled bool) []byte {
	if identifier == SettingCallManagement {
		// The second byte selects one (3) or two (2) presses for mute.
		action := byte(2)
		if enabled {
			action = 3
		}
		return frame(opSettings, []byte{identifier, 0, action, 0, 0})
	}
	v := byte(BoolOff)
	if enabled {
		v = BoolOn
	}
	return ControlCommand(identifier, v)
}

// ControlCommand builds the fixed 11-byte settings frame:
// header + opcode 0x0009 + identifier + 4 data bytes.
func ControlCommand(identifier byte, data1 byte) []byte {
	return frame(opSettings, []byte{identifier, data1, 0x00, 0x00, 0x00})
}

// Rename builds the frame that permanently renames the accessory.
func Rename(name string) []byte {
	b := []byte(name)
	payload := make([]byte, 0, 3+len(b))
	payload = append(payload, 0x01, byte(len(b)), 0x00)
	payload = append(payload, b...)
	return frame(opRename, payload)
}

func frame(opcode uint16, payload []byte) []byte {
	out := make([]byte, 0, len(header)+2+len(payload))
	out = append(out, header...)
	out = append(out, byte(opcode&0xFF), byte(opcode>>8))
	out = append(out, payload...)
	return out
}

// --- Head tracking (opcode 0x0017) ---
//
// Frames on this opcode wrap a protobuf-shaped body:
//
//	04 00 04 00 17 00 | 00 00 10 00 | <len u16le> | <body>
//
// The body's field 8 selects a sensor feature. The value documented by
// librepods (14) is REFUSED by AirPods Pro 3 firmware — it answers with a
// status message instead of streaming. Feature 16 is accepted and produces
// a ~25 Hz stream; found by sweeping ids against that status reply.
const (
	headTrackingFeature = 16
	headTrackingRate    = "01409c0000" // opaque config from the request
)

// HeadSample is one head-tracking reading: six raw signed sensor counts.
//
// Measured against hardware (see docs/PROTOCOL.md):
//
//   - Axes 3–5 are an accelerometer. Tilting the head moves them strongly;
//     turning it — which rotates around gravity — does not. Axis 3 tracks
//     pitch, axis 5 tracks roll.
//   - Axes 0–2 read approximately the same value in every held pose, so they
//     carry rate, not absolute orientation.
//
// There is therefore no absolute yaw in this stream. Scale and units are
// still unestablished, so the axes are exposed as counts and only the
// relationships that were actually measured are named.
type HeadSample struct {
	Axes [6]int16

	// Raw is the whole frame. Only 12 of the 58 payload bytes have been
	// identified; the rest are kept so the remainder can be searched for
	// the rotation sensor that the decoded axes do not provide.
	Raw []byte
}

// yawRateOffset is where a turn-responsive int16 sits in the frame. Found
// by scanning every offset under several encodings for a field that reacts
// to turning far more than to tilting: it repeated across three runs with a
// turn gain of 33–45× resting noise versus 3–5× for tilt. Opposite turns
// integrate to opposite signs (+888 / -398 for 90° left/right), and it
// settles back toward zero when the head stops — so it is a rotation RATE,
// not a heading. None of the six decoded axes carries this.
const yawRateOffset = 49

// YawRate returns the turn-rate field, in raw counts. It is zero when the
// head is still, so heading requires integration and drift correction (see
// internal/headtrack). ok is false when the frame is too short.
func (s HeadSample) YawRate() (int16, bool) {
	if len(s.Raw) < yawRateOffset+2 {
		return 0, false
	}
	return int16(uint16(s.Raw[yawRateOffset]) |
		uint16(s.Raw[yawRateOffset+1])<<8), true
}

// Pitch returns the accelerometer axis that responds to nodding.
func (s HeadSample) Pitch() int16 { return s.Axes[3] }

// Roll returns the accelerometer axis that responds to tilting toward a
// shoulder.
func (s HeadSample) Roll() int16 { return s.Axes[5] }

// HeadTrackingStart asks the accessory to begin streaming sensor data.
func HeadTrackingStart() []byte {
	return SensorFeatureStart(headTrackingFeature)
}

// SensorFeatureStart requests a sensor stream by feature number.
//
// The accessory carries more sensors than head tracking -- AirPods Pro 3 add
// optical heart rate -- and this opcode's feature selector is how a stream is
// chosen. Which numbers are valid is not documented and not guessable: 16
// yields head tracking while the widely documented 14 is refused, which is
// how 16 was found in the first place. Exposed so the selector can be swept
// and acceptance judged by whether frames actually arrive (see
// scripts/sensor-scan.py); an accepted-but-unknown stream is then a decode
// problem rather than a discovery one.
func SensorFeatureStart(feature uint64) []byte {
	cfg, _ := hex.DecodeString(headTrackingRate)
	inner := protoVarint(1, feature)
	inner = append(inner, protoVarint(2, 2)...)
	inner = append(inner, protoBytes(3, cfg)...)
	body := protoVarint(1, 289)
	body = append(body, protoBytes(8, inner)...)
	return headFrame(body)
}

// HeadTrackingStop ends the stream.
func HeadTrackingStop() []byte {
	inner := protoVarint(1, 78)
	inner = append(inner, protoVarint(2, 2)...)
	inner = append(inner, protoBytes(3, make([]byte, 5))...)
	body := protoVarint(1, 126)
	body = append(body, protoVarint(2, 2)...)
	body = append(body, protoBytes(8, inner)...)
	return headFrame(body)
}

func headFrame(body []byte) []byte {
	out := append([]byte{}, header...)
	out = append(out, 0x17, 0x00, 0x00, 0x00, 0x10, 0x00)
	out = append(out, byte(len(body)), byte(len(body)>>8))
	return append(out, body...)
}

func protoVarint(field int, value uint64) []byte {
	out := appendVarint(nil, uint64(field)<<3)
	return appendVarint(out, value)
}

func protoBytes(field int, value []byte) []byte {
	out := appendVarint(nil, uint64(field)<<3|2)
	out = appendVarint(out, uint64(len(value)))
	return append(out, value...)
}

func appendVarint(dst []byte, v uint64) []byte {
	for v >= 0x80 {
		dst = append(dst, byte(v)|0x80)
		v >>= 7
	}
	return append(dst, byte(v))
}

// headSampleOffset is where the six sensor axes begin within a stream
// frame, determined from live captures: the values there move smoothly
// between consecutive samples, unlike the counters and identifiers around
// them.
const headSampleOffset = 61

// parseHeadTracking decodes a sensor frame; ok is false for the shorter
// status replies that share this opcode.
func parseHeadTracking(pkt []byte) (*HeadSample, bool) {
	if len(pkt) < headSampleOffset+12 {
		return nil, false
	}
	s := HeadSample{Raw: clone(pkt)}
	for i := range s.Axes {
		off := headSampleOffset + i*2
		s.Axes[i] = int16(uint16(pkt[off]) | uint16(pkt[off+1])<<8)
	}
	return &s, true
}

// --- Inbound parsing ---

// Parse decodes one inbound L2CAP SEQPACKET frame.
func Parse(pkt []byte) (*Event, error) {
	if len(pkt) >= 4 && bytes.Equal(pkt[:4], handshakeAck) {
		return &Event{HandshakeAck: true}, nil
	}
	if len(pkt) < 6 {
		return nil, fmt.Errorf("aap: frame too short (%d bytes)", len(pkt))
	}
	if !bytes.Equal(pkt[:4], header) {
		// Unknown transport-level frame; not fatal.
		return &Event{Unknown: &UnknownEvent{Payload: clone(pkt)}}, nil
	}
	opcode := uint16(pkt[4]) | uint16(pkt[5])<<8
	payload := pkt[6:]
	switch opcode {
	case opBattery:
		readings, err := parseBattery(payload)
		if err != nil {
			return nil, err
		}
		return &Event{Battery: readings}, nil
	case opEarDetection:
		if len(payload) < 2 {
			return nil, fmt.Errorf("aap: ear detection payload too short")
		}
		return &Event{Ear: &EarEvent{
			Primary:   EarPlacement(payload[0]),
			Secondary: EarPlacement(payload[1]),
		}}, nil
	case opBudRole:
		if len(payload) < 3 {
			return nil, fmt.Errorf("aap: bud role payload too short")
		}
		// Role IDs differ from battery component masks.
		var primary Component
		switch payload[0] {
		case 1:
			primary = ComponentLeft
		case 2:
			primary = ComponentRight
		}
		return &Event{PrimaryBud: &primary}, nil
	case opSettings:
		if len(payload) < 2 {
			return nil, fmt.Errorf("aap: settings payload too short")
		}
		value := payload[1]
		if payload[0] == SettingCallManagement {
			if len(payload) < 3 || payload[1] != 0 || (payload[2] != 2 && payload[2] != 3) {
				return nil, fmt.Errorf("aap: unsupported call management encoding")
			}
			value = BoolOff
			if payload[2] == 3 {
				value = BoolOn
			}
		}
		return &Event{Setting: &SettingEvent{Identifier: payload[0], Value: value}}, nil
	case opConversation:
		// Payload: 02 00 01 [level]
		if len(payload) >= 4 && payload[0] == 0x02 && payload[1] == 0x00 {
			return &Event{Conversation: &ConversationEvent{Level: payload[3]}}, nil
		}
		return &Event{Unknown: &UnknownEvent{Opcode: opcode, Payload: clone(payload)}}, nil
	case opStemPress:
		if len(payload) < 2 {
			return nil, fmt.Errorf("aap: stem press payload too short")
		}
		return &Event{StemPress: &StemPressEvent{Press: payload[0], Bud: payload[1]}}, nil
	case opMetadata:
		return &Event{Metadata: parseMetadata(payload)}, nil
	case opHeadTracking:
		if sample, ok := parseHeadTracking(pkt); ok {
			return &Event{Head: sample}, nil
		}
		// Short frames on this opcode are status replies, not samples.
		return &Event{Unknown: &UnknownEvent{Opcode: opcode, Payload: clone(payload)}}, nil
	default:
		return &Event{Unknown: &UnknownEvent{Opcode: opcode, Payload: clone(payload)}}, nil
	}
}

// parseBattery decodes: count(1) then count × [component(1) 0x01 level(1)
// state(1) 0x01].
func parseBattery(p []byte) ([]BatteryReading, error) {
	if len(p) < 1 {
		return nil, fmt.Errorf("aap: empty battery payload")
	}
	count := int(p[0])
	const stride = 5
	if count > 8 || len(p) < 1+count*stride {
		return nil, fmt.Errorf("aap: battery payload truncated: %d entries in %d bytes",
			count, len(p)-1)
	}
	readings := make([]BatteryReading, 0, count)
	for i := range count {
		e := p[1+i*stride : 1+(i+1)*stride]
		level := int(e[2])
		if level > 100 {
			level = -1
		}
		readings = append(readings, BatteryReading{
			Component: Component(e[0]),
			Level:     level,
			State:     ChargeState(e[3]),
		})
	}
	return readings, nil
}

// parseMetadata extracts the null-terminated identity strings. The exact
// preamble length varies across firmware, so instead of assuming a fixed
// offset it splits on NUL and keeps the chunks that look like text. Names may
// contain arbitrary UTF-8 (e.g. curly apostrophes), so validation is done on
// runes, not ASCII bytes.
func parseMetadata(p []byte) *Metadata {
	fields := make([]string, 0, 8)
	for chunk := range bytes.SplitSeq(p, []byte{0x00}) {
		if s, isText := textField(chunk); isText {
			fields = append(fields, s)
		}
	}
	md := &Metadata{}
	assign := []*string{&md.Name, &md.ModelNumber, &md.Manufacturer,
		&md.SerialNumber, &md.FirmwareVersion}
	for i, f := range fields {
		if i >= len(assign) {
			break
		}
		*assign[i] = f
	}
	// Pro 3 may send a long internal version in field 4 and a short
	// public firmware identifier (8Axxx, 9Bxxx, ...) in field 10.
	if len(fields) > 10 && len(fields[10]) >= 4 && len(fields[10]) <= 12 {
		version := fields[10]
		if version[0] >= '0' && version[0] <= '9' && version[1] >= 'A' && version[1] <= 'Z' {
			md.FirmwareVersion = version
		}
	}
	return md
}

// textField trims leading binary bytes from a chunk and reports whether the
// remainder is a plausible human-readable string (valid UTF-8, >= 2 graphic
// runes, no controls).
func textField(chunk []byte) (string, bool) {
	start := 0
	for start < len(chunk) {
		r, n := utf8.DecodeRune(chunk[start:])
		if !(r == utf8.RuneError && n == 1) && unicode.IsGraphic(r) {
			break
		}
		start++
	}
	s := chunk[start:]
	if len(s) < 2 || !utf8.Valid(s) {
		return "", false
	}
	runes := 0
	for _, r := range string(s) {
		if !unicode.IsGraphic(r) {
			return "", false
		}
		runes++
	}
	return string(s), runes >= 2
}

func clone(b []byte) []byte {
	out := make([]byte, len(b))
	copy(out, b)
	return out
}
