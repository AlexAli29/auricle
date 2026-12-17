package audio

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

const controlDevice = "AA:BB:CC:DD:EE:FF"

// The double exposes an unrelated speaker first and a Bluetooth sink in
// reverse channel order. Only two specific write commands are permitted.
func mockPactl(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	executable := filepath.Join(dir, "pactl")
	const script = `#!/bin/sh
set -eu
case "$*" in
 "-f json list cards")
  active=a2dp-sink
  if test -f "$FIXTURE/switched"; then active=a2dp-sink-aac; fi
  printf '[{"name":"alsa_card.pci", "active_profile":"analog-output", "profiles":{}},
    {"name":"bluez_card.AA_BB_CC_DD_EE_FF","active_profile":"%s",
     "properties":{"api.bluez5.address":"AA:BB:CC:DD:EE:FF"},
     "profiles":{"headset-head-unit":{}, "a2dp-sink-aac":{"available":true},
      "a2dp-sink":{"available":true},"a2dp-sink-sbc":{"available":false},
      "a2dp-sink-mp3":{"available":"no"},"a2dp-source":{},"off":{}}}]\n' "$active"
  ;;
 "-f json list sinks")
  left=18000; right=36000; order="front-right,front-left"
  if test -f "$FIXTURE/balanced"; then left=36000; right=9000; fi
  if test -f "$FIXTURE/mono"; then order=mono; fi
  if test -f "$FIXTURE/silent"; then left=0; right=0; fi
  printf '[{"name":"alsa_output.pci","channel_map":"front-left,front-right"},
   {"name":"bluez_output.AA_BB_CC_DD_EE_FF.99","channel_map":"front-left,front-right",
    "properties":{"api.bluez5.address":"00:11:22:33:44:55"},
    "volume":{"front-left":{"value":50000},"front-right":{"value":50000}}},
   {"name":"bluez_output.AA_BB_CC_DD_EE_FF.1","channel_map":"%s",
    "volume":{"front-left":{"value":%s},"front-right":{"value":%s}}}]\n' "$order" "$left" "$right"
  ;;
 "set-card-profile bluez_card.AA_BB_CC_DD_EE_FF a2dp-sink-aac") : > "$FIXTURE/switched";;
 "set-sink-volume bluez_output.AA_BB_CC_DD_EE_FF.1 9000 36000") : > "$FIXTURE/balanced";;
 *) echo "$*" > "$FIXTURE/unexpected"; exit 5;;
esac
`
	if err := os.WriteFile(executable, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	t.Setenv("FIXTURE", dir)
	t.Cleanup(func() {
		b, err := os.ReadFile(filepath.Join(dir, "unexpected"))
		if !os.IsNotExist(err) {
			t.Errorf("unexpected audio command %s %v", b, err)
		}
	})
	return dir
}

func TestAudioControls(t *testing.T) {
	mockPactl(t)
	ctx := t.Context()
	actual, err := AudioControls(ctx, controlDevice, "", nil)
	if err != nil || !slices.Equal(actual.Codecs, []string{"a2dp-sink", "a2dp-sink-aac"}) || actual.Codec != "a2dp-sink" || actual.Balance == nil || *actual.Balance != 50 {
		t.Fatalf("initial controls %+v %v", actual, err)
	}
	actual, err = AudioControls(ctx, controlDevice, "a2dp-sink-aac", nil)
	if err != nil || actual.Codec != "a2dp-sink-aac" {
		t.Fatalf("codec %+v %v", actual, err)
	}
	desired := -75
	actual, err = AudioControls(ctx, controlDevice, "", &desired)
	if err != nil || actual.Balance == nil || *actual.Balance != desired {
		t.Fatalf("balance %+v %v", actual, err)
	}
}

func TestNoFallbackToDefaultOutput(t *testing.T) {
	dir := mockPactl(t)
	ctx := t.Context()
	for _, address := range []string{"", "AA", "AA:BB:CC:DD:EE:11"} {
		if _, err := AudioControls(ctx, address, "", nil); err == nil {
			t.Fatalf("matched unavailable device %q", address)
		}
	}
	for _, codec := range []string{"headset-head-unit", "a2dp-sink-sbc", "--help", "off", "a2dp-source"} {
		if _, err := AudioControls(ctx, controlDevice, codec, nil); err == nil {
			t.Fatalf("accepted %q", codec)
		}
	}
	for _, balance := range []int{-101, 101} {
		if _, err := AudioControls(ctx, controlDevice, "", &balance); err == nil {
			t.Fatalf("accepted %d", balance)
		}
	}
	for _, kind := range []string{"silent", "mono"} {
		flag := filepath.Join(dir, kind)
		if err := os.WriteFile(flag, nil, 0600); err != nil {
			t.Fatal(err)
		}
		if v, err := AudioControls(ctx, controlDevice, "", nil); err != nil || v.Balance != nil {
			t.Fatalf("%s: reported ambiguous balance %+v %v", kind, v, err)
		}
		zero := 0
		if _, err := AudioControls(ctx, controlDevice, "", &zero); err == nil {
			t.Fatalf("%s: accepted balance", kind)
		}
		if err := os.Remove(flag); err != nil {
			t.Fatal(err)
		}
	}
}

func TestBalanceExtremesKeepTheCurrentPeak(t *testing.T) {
	for _, tc := range []struct {
		balance     int
		left, right string
	}{
		{-100, "31045", "0"}, {0, "31045", "31045"}, {100, "0", "31045"},
	} {
		left, right := (stereo{left: 0, right: 31045}).volumes(tc.balance)
		if left != tc.left || right != tc.right {
			t.Errorf("%d: got %s %s", tc.balance, left, right)
		}
	}
}
