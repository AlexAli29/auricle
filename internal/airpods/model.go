// Package airpods recognizes AirPods-family devices from BlueZ metadata and
// describes their capabilities.
package airpods

import (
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
	Name string
	Kind Kind
	Caps Capabilities
}

const appleVendorID = 0x004C

// Bluetooth SIG-style modalias product IDs observed for AirPods models.
// Sources: public reverse-engineering projects (OpenPods device lists,
// librepods) and local observation.
var modelsByProduct = map[uint16]Model{
	0x2002: {"AirPods (1st generation)", KindAirPods, Capabilities{EarDetection: true}},
	0x200F: {"AirPods (2nd generation)", KindAirPods, Capabilities{EarDetection: true}},
	0x2013: {"AirPods (3rd generation)", KindAirPods, Capabilities{EarDetection: true, HeadTracking: true}},
	0x2019: {"AirPods (3rd generation)", KindAirPods, Capabilities{EarDetection: true, HeadTracking: true}},
	0x200E: {"AirPods Pro", KindAirPodsPro, Capabilities{NoiseControl: true, EarDetection: true, HeadTracking: true}},
	0x2014: {"AirPods Pro (2nd generation)", KindAirPodsPro, Capabilities{NoiseControl: true, AdaptiveMode: true, EarDetection: true, HeadTracking: true, ConversationAwareness: true}},
	0x2024: {"AirPods Pro (2nd generation)", KindAirPodsPro, Capabilities{NoiseControl: true, AdaptiveMode: true, EarDetection: true, HeadTracking: true, ConversationAwareness: true}},
	// 0x2027 verified locally: reports model number A3064 (AirPods Pro 3).
	0x2027: {"AirPods Pro 3", KindAirPodsPro, Capabilities{HeartRate: true, NoiseControl: true, AdaptiveMode: true, EarDetection: true, HeadTracking: true, ConversationAwareness: true}},
	0x200A: {"AirPods Max", KindAirPodsMax, Capabilities{NoiseControl: true, EarDetection: true, HeadTracking: true}},
	0x201F: {"AirPods Max", KindAirPodsMax, Capabilities{NoiseControl: true, EarDetection: true, HeadTracking: true}},
	0x2032: {"AirPods 4", KindAirPods, Capabilities{EarDetection: true, HeadTracking: true}},
	0x2033: {"AirPods 4 (ANC)", KindAirPods, Capabilities{NoiseControl: true, AdaptiveMode: true, EarDetection: true, HeadTracking: true, ConversationAwareness: true}},
}

// Identify decides whether a device is AirPods-family, using the modalias
// (e.g. "bluetooth:v004Cp2027dD415") and falling back to name heuristics for
// unknown product IDs. ok is false for non-Apple or non-AirPods devices.
func Identify(modalias, name string) (Model, bool) {
	vendor, product, parsed := parseModalias(modalias)
	if parsed {
		if vendor != appleVendorID {
			return Model{}, false
		}
		if m, known := modelsByProduct[product]; known {
			return m, true
		}
		// Apple device with an unrecognized product ID: fall through to the
		// name heuristic so brand-new models still work.
	}
	lower := strings.ToLower(name)
	if !strings.Contains(lower, "airpods") {
		return Model{}, false
	}
	switch {
	case strings.Contains(lower, "max"):
		return Model{"AirPods Max", KindAirPodsMax, Capabilities{NoiseControl: true, EarDetection: true}}, true
	case strings.Contains(lower, "pro"):
		return Model{"AirPods Pro", KindAirPodsPro, Capabilities{NoiseControl: true, AdaptiveMode: true, EarDetection: true, ConversationAwareness: true}}, true
	default:
		return Model{"AirPods", KindAirPods, Capabilities{EarDetection: true}}, true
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
	s, found := strings.CutPrefix(modalias, "bluetooth:")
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
