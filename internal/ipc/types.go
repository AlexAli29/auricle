// Package ipc implements the local control socket: newline-delimited JSON
// over a Unix domain socket (see docs/IPC.md).
package ipc

import "encoding/json"

// Request is a client → daemon call.
type Request struct {
	ID     int64           `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params,omitempty"`
}

// Response answers a Request.
type Response struct {
	ID     int64  `json:"id"`
	Result any    `json:"result,omitempty"`
	Error  *Error `json:"error,omitempty"`
}

// Event is an unsolicited daemon → client push.
type Event struct {
	Event string `json:"event"`
	Data  any    `json:"data"`
}

// Error is a structured method failure.
type Error struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// Error codes (docs/IPC.md).
const (
	CodeBadRequest         = "bad_request"
	CodeUnknownMethod      = "unknown_method"
	CodeDeviceNotFound     = "device_not_found"
	CodeDeviceNotConnected = "device_not_connected"
	CodeNotSupported       = "not_supported"
	CodeInternal           = "internal"
)

// --- State payloads ---

// FullState is the root object of the "state" event and get_state result.
type FullState struct {
	DaemonVersion string        `json:"daemon_version"`
	Devices       []DeviceState `json:"devices"`
	// Spatial describes the binaural renderer. It sits at the top level
	// rather than per-device because the renderer is a system-wide audio
	// sink, not a property of one accessory.
	Spatial SpatialState `json:"spatial"`
}

// SpatialState mirrors docs/IPC.md.
type SpatialState struct {
	// Enabled is the user's intent; Active is whether audio is genuinely
	// being spatialised. They differ while the graph is starting or after a
	// failure, and the UI should show a switch from Enabled but report
	// trouble from Active.
	Enabled bool `json:"enabled"`
	Active  bool `json:"active"`
	// Available is false when the machine cannot run the feature at all, in
	// which case Reason and Fix say why and what to do about it.
	Available bool   `json:"available"`
	Sink      string `json:"sink,omitempty"`
	Reason    string `json:"reason,omitempty"`
	Fix       string `json:"fix,omitempty"`
}

// DeviceState mirrors docs/IPC.md.
type DeviceState struct {
	Address      string       `json:"address"`
	Name         string       `json:"name"`
	Model        string       `json:"model"`
	ModelKind    string       `json:"model_kind"`
	Paired       bool         `json:"paired"`
	Connected    bool         `json:"connected"`
	Connecting   bool         `json:"connecting"`
	AAPConnected bool         `json:"aap_connected"`
	Battery      BatteryState `json:"battery"`
	Ear          EarState     `json:"ear"`
	NoiseMode    string       `json:"noise_mode"`
	// WornSide / StowedSide name the physical earbud that is out of the
	// case and the one inside it ("left", "right", or "" when unknown).
	// The accessory protocol reports placement as primary/secondary with
	// no side, so the daemon derives this from which bud is awake; the
	// value is computed before any coarse fallback data is merged in.
	WornSide   string `json:"worn_side"`
	StowedSide string `json:"stowed_side"`
	// ConversationAwareness is "on", "off", or "unknown" until the
	// accessory reports it.
	ConversationAwareness string `json:"conversation_awareness"`
	// Settings holds every on/off accessory setting this device has
	// reported, keyed by wire name (see aap.BoolSettings) with values
	// "on" or "off". Absent keys mean the device never reported them, so
	// frontends should not offer a control for them.
	Settings map[string]string `json:"settings"`
	// Levels holds reported 0–100 accessory settings, keyed by wire name
	// (see aap.LevelSettings). Absent keys were never reported.
	Levels       map[string]int `json:"levels"`
	Capabilities Capabilities   `json:"capabilities"`
	AudioProfile string         `json:"audio_profile"`
	Firmware     string         `json:"firmware,omitempty"`
	ModelNumber  string         `json:"model_number,omitempty"`
}

// BatteryState groups per-component readings.
type BatteryState struct {
	Left  ComponentBattery `json:"left"`
	Right ComponentBattery `json:"right"`
	Case  ComponentBattery `json:"case"`
}

// ComponentBattery is one part's charge state. Level is -1 when unknown.
type ComponentBattery struct {
	Level    int  `json:"level"`
	Charging bool `json:"charging"`
	Present  bool `json:"present"`
}

// EarState reports bud placement (primary bud first; the protocol does not
// attribute left/right).
type EarState struct {
	Primary   string `json:"primary"`
	Secondary string `json:"secondary"`
}

// Capabilities mirrors airpods.Capabilities on the wire.
type Capabilities struct {
	NoiseControl          bool `json:"noise_control"`
	AdaptiveMode          bool `json:"adaptive_mode"`
	EarDetection          bool `json:"ear_detection"`
	ConversationAwareness bool `json:"conversation_awareness"`
	HeadTracking          bool `json:"head_tracking"`
}

// Check is one diagnostics result row.
type Check struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Status string `json:"status"` // ok | warn | fail
	Detail string `json:"detail"`
}
