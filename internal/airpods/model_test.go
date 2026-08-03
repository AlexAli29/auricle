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
