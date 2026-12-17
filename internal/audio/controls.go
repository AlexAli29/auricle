package audio

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Controls contains only values read back from the selected Bluetooth card.
// Codec names are server profile IDs, including the generic A2DP profile.
type Controls struct {
	Codecs  []string `json:"codecs"`
	Codec   string   `json:"codec"`
	Balance *int     `json:"balance,omitempty"`
}

type pulseSink struct {
	Name       string `json:"name"`
	ChannelMap string `json:"channel_map"`
	Volume     map[string]struct {
		Value *int `json:"value"`
	} `json:"volume"`
	Properties map[string]any `json:"properties"`
}

type stereo struct {
	name        string
	left, right int
	reversed    bool
}

func (s stereo) balance() int {
	return int(math.Round(100 * float64(s.right-s.left) / float64(max(s.left, s.right))))
}

// Preserve the peak channel and the server's channel order. Do not alter
// mute, the default sink or any other device's output.
func (s stereo) volumes(balance int) (string, string) {
	peak := max(s.left, s.right)
	left := int(math.Round(float64(peak) * float64(100-max(0, balance)) / 100))
	right := int(math.Round(float64(peak) * float64(100+min(0, balance)) / 100))
	if s.reversed {
		left, right = right, left
	}
	return strconv.Itoa(left), strconv.Itoa(right)
}

func stereoSink(ctx context.Context, address string) (*stereo, error) {
	out, err := exec.CommandContext(ctx, "pactl", "-f", "json", "list", "sinks").Output()
	if err != nil {
		return nil, fmt.Errorf("listing Bluetooth outputs: %w", err)
	}
	var sinks []pulseSink
	if err := json.Unmarshal(out, &sinks); err != nil {
		return nil, fmt.Errorf("parsing audio outputs: %w", err)
	}
	var selected *stereo
	for _, s := range sinks {
		name := strings.ToUpper(s.Name)
		token := addrToken(address)
		matches := func(prefix string) bool { return name == prefix+token || strings.HasPrefix(name, prefix+token+".") }
		if !matches("BLUEZ_OUTPUT.") && !matches("BLUEZ_SINK.") {
			continue
		}
		if advertised, _ := s.Properties["api.bluez5.address"].(string); advertised != "" && !strings.EqualFold(advertised, address) {
			continue
		}
		order := strings.ReplaceAll(s.ChannelMap, " ", "")
		if order != "front-left,front-right" && order != "front-right,front-left" {
			continue
		}
		left, right := s.Volume["front-left"].Value, s.Volume["front-right"].Value
		if left == nil || right == nil || *left < 0 || *right < 0 || max(*left, *right) == 0 {
			continue
		}
		if selected != nil {
			return nil, fmt.Errorf("multiple Bluetooth outputs for %s", address)
		}
		selected = &stereo{name: s.Name, left: *left, right: *right, reversed: order == "front-right,front-left"}
	}
	return selected, nil
}

func isPlaybackProfile(name string) bool {
	return strings.HasPrefix(name, "a2dp-sink") || strings.HasPrefix(name, "a2dp_sink")
}

func listCodecs(ctx context.Context, address string) (string, Controls, error) {
	controls := Controls{Codecs: []string{}}
	mac, err := net.ParseMAC(address)
	if err != nil || len(mac) != 6 || !strings.EqualFold(mac.String(), address) {
		return "", controls, fmt.Errorf("invalid Bluetooth address")
	}
	card, err := new(pactlBackend).card(ctx, address)
	if err != nil {
		return "", controls, err
	}
	if !strings.EqualFold(card.Name, "bluez_card."+addrToken(address)) {
		return "", controls, fmt.Errorf("no exact Bluetooth card match for %s", address)
	}
	if addr := card.Properties["api.bluez5.address"]; addr != "" && !strings.EqualFold(addr, address) {
		return "", controls, fmt.Errorf("Bluetooth card identity mismatch")
	}
	for name, profile := range card.Profiles {
		if !isPlaybackProfile(name) {
			continue
		}
		info, ok := profile.(map[string]any)
		if !ok || info["available"] == false || info["available"] == "no" || info["sinks"] == float64(0) {
			continue
		}
		controls.Codecs = append(controls.Codecs, name)
	}
	slices.Sort(controls.Codecs)
	if isPlaybackProfile(card.ActiveProfile) {
		controls.Codec = card.ActiveProfile
	}
	return card.Name, controls, nil
}

// AudioControls queries or changes a single setting. The caller serializes
// writes and supplies a deadline for the entire request including readback.
func AudioControls(ctx context.Context, address, codec string, balance *int) (Controls, error) {
	if codec != "" && balance != nil || balance != nil && (*balance < -100 || *balance > 100) {
		return Controls{}, fmt.Errorf("invalid audio controls")
	}
	card, state, err := listCodecs(ctx, address)
	if err != nil {
		return Controls{}, err
	}
	if codec != "" && !slices.Contains(state.Codecs, codec) {
		return Controls{}, fmt.Errorf("A2DP profile unavailable for this device")
	}
	if codec != "" && codec != state.Codec {
		if err := exec.CommandContext(ctx, "pactl", "set-card-profile", card, codec).Run(); err != nil {
			return Controls{}, fmt.Errorf("selecting A2DP profile: %w", err)
		}
		// PipeWire replaces the output node asynchronously on profile changes.
		for attempt := 0; attempt < 6; attempt++ {
			select {
			case <-ctx.Done():
				return Controls{}, ctx.Err()
			case <-time.After(100 * time.Millisecond):
			}
			_, state, err = listCodecs(ctx, address)
			if err == nil && state.Codec == codec {
				break
			}
		}
		if err != nil {
			return Controls{}, err
		}
		if state.Codec != codec {
			return Controls{}, fmt.Errorf("audio server did not confirm selected codec")
		}
	}
	sink, err := stereoSink(ctx, address)
	if err != nil {
		return Controls{}, err
	}
	if balance != nil {
		if sink == nil {
			return Controls{}, fmt.Errorf("no adjustable stereo output for this device")
		}
		left, right := sink.volumes(*balance)
		if err := exec.CommandContext(ctx, "pactl", "set-sink-volume", sink.name, left, right).Run(); err != nil {
			return Controls{}, fmt.Errorf("setting channel balance: %w", err)
		}
		sink, err = stereoSink(ctx, address)
		if err != nil {
			return Controls{}, err
		}
		if sink == nil {
			return Controls{}, fmt.Errorf("stereo output disappeared during adjustment")
		}
	}
	if sink != nil {
		v := sink.balance()
		state.Balance = &v
	}
	return state, nil
}
