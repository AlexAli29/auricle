// Package airpods recognizes AirPods-family devices from BlueZ metadata and
// describes their capabilities.
package airpods

import (
	_ "embed"
	"encoding/json"
	"strings"
)

// Kind selects the product family (frontends use it to pick an illustration).
type Kind string

const (
	KindAirPods    Kind = "airpods"
	KindAirPodsPro Kind = "airpods_pro"
	KindAirPodsMax Kind = "airpods_max"
	KindUnknown    Kind = "unknown"
)

// Capabilities describes what a model supports.
type Capabilities struct {
	HeartRate             bool `json:"heart_rate"`
	NoiseControl          bool `json:"noise_control"`
	AdaptiveMode          bool `json:"adaptive_mode"`
	EarDetection          bool `json:"ear_detection"`
	ConversationAwareness bool `json:"conversation_awareness"`

	// HeadTracking reports whether the model carries motion sensors, and so
	// whether head-tracked spatial audio can work at all. The first two AirPods
	// generations have no such sensors: offering the feature there would promise
	// something the hardware cannot do.
	//
	// Only 0x2027 is verified locally. The rest follows Apple's own published
	// support for head-tracked spatial audio, which is an inference from vendor
	// documentation rather than a measurement -- treat corrections from other
	// hardware as more authoritative than this table.
	HeadTracking bool `json:"head_tracking"`
}

// Model is a recognized product.
type Model struct {
	ID   string       `json:"id"`
	Name string       `json:"name"`
	Kind Kind         `json:"kind"`
	Caps Capabilities `json:"capabilities"`
}

const appleVendorID = 0x004C

// The simulator consumes the same catalogue. See DEVICE_CAPABILITIES.md for sources.
//
//go:embed models.json
var catalog []byte

var modelsByProduct = make(map[uint16]Model)
var modelsByNumber = make(map[string]Model)
var modelsByName = make(map[string]Model)

func init() {
	var entries []struct {
		Model
		Products []string
		Numbers  []string
	}
	if err := json.Unmarshal(catalog, &entries); err != nil {
		panic(err)
	}
	for _, entry := range entries {
		name := strings.ToLower(entry.Name)
		if entry.ID == "" || name == "" || modelsByName[name].ID != "" {
			panic("invalid AirPods model: " + name)
		}
		modelsByName[name] = entry.Model
		for _, hex := range entry.Products {
			pid, err := parseHex16(hex)
			if err != nil || modelsByProduct[pid].ID != "" {
				panic("invalid or duplicate AirPods PID: " + hex)
			}
			modelsByProduct[pid] = entry.Model
		}
		for _, number := range entry.Numbers {
			if modelsByNumber[number].ID != "" {
				panic("duplicate AirPods model number: " + number)
			}
			modelsByNumber[number] = entry.Model
		}
	}
}

// Identify matches the BlueZ product before considering a user-editable alias.
func Identify(modalias, name string) (Model, bool) {
	return IdentifyWithNumber(modalias, name, "")
}

// IdentifyWithNumber can refine an uncertain name after the first AAP metadata
// packet. Only the verified Bluetooth product may enable the workout channel.
func IdentifyWithNumber(modalias, name, number string) (Model, bool) {
	vendor, product, parsed := parseModalias(modalias)
	if parsed {
		if vendor != appleVendorID {
			return Model{}, false
		}
		if m, known := modelsByProduct[product]; known {
			return m, true
		}
	}
	if m, ok := modelsByNumber[strings.ToUpper(strings.TrimSpace(number))]; ok {
		m.Caps.HeartRate = false
		return m, true
	}
	lower := strings.ToLower(name)
	_, suffix, ok := strings.Cut(lower, "airpods")
	if !ok {
		return Model{}, false
	}
	// Match an explicit generation, including aliases prefixed with the
	// owner's name. Do not infer a particular connector from a generic name.
	if m, ok := modelsByName["airpods "+strings.TrimSpace(suffix)]; ok {
		m.Caps.HeartRate = false
		return m, true
	}
	suffix = strings.TrimSpace(suffix)
	caps := Capabilities{EarDetection: true}
	switch {
	case strings.HasPrefix(suffix, "max"):
		caps.NoiseControl = true
		return Model{Name: "AirPods Max", Kind: KindAirPodsMax, Caps: caps}, true
	case strings.HasPrefix(suffix, "pro"):
		caps.NoiseControl = true
		return Model{Name: "AirPods Pro", Kind: KindAirPodsPro, Caps: caps}, true
	default:
		return Model{Name: "AirPods", Kind: KindAirPods, Caps: caps}, true
	}
}

// ProductID returns the Bluetooth product ID from a BlueZ modalias, for
// matching against the model field of BLE advertisements. ok is false for a
// missing or malformed modalias, or a non-Apple vendor.
func ProductID(modalias string) (product uint16, ok bool) {
	vendor, product, parsed := parseModalias(modalias)
	if !parsed || vendor != appleVendorID {
		return 0, false
	}
	return product, true
}

// parseModalias extracts vendor and product from a BlueZ modalias string of
// the form "bluetooth:vXXXXpYYYYdZZZZ" (hex, case-insensitive).
func parseModalias(modalias string) (vendor, product uint16, ok bool) {
	s, found := strings.CutPrefix(strings.ToLower(modalias), "bluetooth:")
	if !found {
		return 0, 0, false
	}
	vi := strings.IndexByte(s, 'v')
	pi := strings.IndexByte(s, 'p')
	if vi != 0 || pi != 5 || len(s) < 10 {
		return 0, 0, false
	}
	v, err1 := parseHex16(s[1:5])
	p, err2 := parseHex16(s[6:10])
	if err1 != nil || err2 != nil {
		return 0, 0, false
	}
	return v, p, true
}

func parseHex16(s string) (uint16, error) {
	var v uint16
	for i := 0; i < len(s); i++ {
		c := s[i]
		var d uint16
		switch {
		case c >= '0' && c <= '9':
			d = uint16(c - '0')
		case c >= 'a' && c <= 'f':
			d = uint16(c-'a') + 10
		case c >= 'A' && c <= 'F':
			d = uint16(c-'A') + 10
		default:
			return 0, errInvalidHex
		}
		v = v<<4 | d
	}
	return v, nil
}

type hexError struct{}

func (hexError) Error() string { return "invalid hex digit" }

var errInvalidHex = hexError{}
