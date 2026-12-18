package airpods_test

import (
	"testing"

	"github.com/AlexAli29/auricle/internal/airpods"
)

func TestIdentify(t *testing.T) {
	tests := []struct {
		name     string
		modalias string
		devName  string
		wantOK   bool
		wantKind airpods.Kind
		wantANC  bool
	}{
		{"airpods 2", "bluetooth:v004Cp200FdD415", "наушники AirPods (Мария)", true, airpods.KindAirPods, false},
		{"airpods pro 2 usb-c", "bluetooth:v004Cp2024d0429", "Buds", true, airpods.KindAirPodsPro, true},
		{"unknown apple product falls back to name", "bluetooth:v004Cp9999d0001", "Alex's AirPods Pro", true, airpods.KindAirPodsPro, true},
		{"unknown apple product, non-airpods name", "bluetooth:v004Cp9999d0001", "Magic Mouse", false, airpods.KindUnknown, false},
		{"non-apple vendor", "bluetooth:v0075p1234d0001", "Galaxy Buds", false, airpods.KindUnknown, false},
		{"no modalias, airpods max name", "", "Studio AirPods Max", true, airpods.KindAirPodsMax, true},
		{"no modalias, unrelated", "", "JBL Flip", false, airpods.KindUnknown, false},
		{"malformed modalias, airpods name", "usb:v1234", "AirPods", true, airpods.KindAirPods, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			model, ok := airpods.Identify(tt.modalias, tt.devName)
			if ok != tt.wantOK {
				t.Fatalf("ok = %v, want %v", ok, tt.wantOK)
			}
			if !ok {
				return
			}
			if model.Kind != tt.wantKind {
				t.Errorf("kind = %v, want %v", model.Kind, tt.wantKind)
			}
			if model.Caps.NoiseControl != tt.wantANC {
				t.Errorf("noise control = %v, want %v", model.Caps.NoiseControl, tt.wantANC)
			}
		})
	}
}

func TestCatalogueIdentities(t *testing.T) {
	for _, tc := range []struct {
		pid, number, id string
		noise, adaptive bool
	}{
		{"2002", "A1523", "airpods-1", false, false},
		{"200F", "A2031", "airpods-2", false, false},
		{"2013", "A2564", "airpods-3", false, false},
		{"2019", "A3050", "airpods-4", false, false},
		{"201B", "A3056", "airpods-4-anc", true, true},
		{"2036", "A3532", "airpods-5", true, true},
		{"2037", "A3531", "airpods-5", true, true},
		{"2030", "A3440", "airpods-5-wireless", true, true},
		{"2032", "A3439", "airpods-5-wireless", true, true},
		{"200E", "A2083", "pro-1", true, false},
		{"2014", "A2698", "pro-2", true, true},
		{"2024", "A3048", "pro-2-usbc", true, true},
		{"2027", "A3064", "pro-3", true, true},
		{"200A", "A2096", "max-1", true, false},
		{"201F", "A3184", "max-1-usbc", true, false},
		{"202D", "A3454", "max-2", true, true},
	} {
		t.Run(tc.pid, func(t *testing.T) {
			m, ok := airpods.IdentifyWithNumber("bluetooth:v004Cp"+tc.pid+"d0000", "unrelated alias", "A1523")
			if !ok || m.ID != tc.id || m.Caps.NoiseControl != tc.noise || m.Caps.AdaptiveMode != tc.adaptive || m.Caps.HeartRate != (tc.id == "pro-3") {
				t.Fatalf("unexpected product %+v", m)
			}
			alt, ok := airpods.IdentifyWithNumber("bluetooth:v004Cpffffd0000", "alias", tc.number)
			if !ok || alt.ID != tc.id || alt.Caps.HeartRate {
				t.Errorf("metadata resolved to %+v", alt)
			}
		})
	}
	if _, ok := airpods.IdentifyWithNumber("BLUETOOTH:V0075P2027D0001", "AirPods Pro 3", "A3064"); ok {
		t.Fatal("accepted another vendor")
	}
	if m, ok := airpods.Identify("", "Alex’s AirPods Pro 3"); !ok || m.Caps.HeartRate {
		t.Fatal("name must not authorize heart rate")
	}
}
