package audio

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os/exec"
	"strings"
)

// pactlBackend drives PulseAudio (or PipeWire's pulse shim) via pactl.
type pactlBackend struct {
	log *slog.Logger
}

func (*pactlBackend) name() string { return "pactl" }

type pactlCard struct {
	Name          string            `json:"name"`
	ActiveProfile string            `json:"active_profile"`
	Properties    map[string]string `json:"properties"`
	Profiles      map[string]any    `json:"profiles"`
}

func (b *pactlBackend) card(ctx context.Context, address string) (*pactlCard, error) {
	out, err := exec.CommandContext(ctx, "pactl", "-f", "json", "list", "cards").Output()
	if err != nil {
		return nil, fmt.Errorf("pactl list cards: %w", err)
	}
	var cards []pactlCard
	if err := json.Unmarshal(out, &cards); err != nil {
		return nil, fmt.Errorf("parsing pactl output: %w", err)
	}
	upper := strings.ToUpper(address)
	token := addrToken(address)
	for i := range cards {
		card := &cards[i]
		if strings.ToUpper(card.Properties["device.string"]) == upper ||
			strings.Contains(card.Name, token) {
			return card, nil
		}
	}
	return nil, fmt.Errorf("no audio card for device %s", address)
}

func (b *pactlBackend) current(ctx context.Context, address string) (Profile, error) {
	card, err := b.card(ctx, address)
	if err != nil {
		return ProfileUnknown, err
	}
	return classifyProfile(card.ActiveProfile), nil
}

func (b *pactlBackend) set(ctx context.Context, address string, p Profile) error {
	card, err := b.card(ctx, address)
	if err != nil {
		return err
	}
	target := ""
	for name := range card.Profiles {
		if classifyProfile(name) != p || strings.EqualFold(name, "off") {
			continue
		}
		if target == "" || len(name) < len(target) {
			target = name
		}
	}
	if target == "" {
		return fmt.Errorf("device %s offers no %s profile", address, p)
	}
	out, err := exec.CommandContext(ctx, "pactl", "set-card-profile", card.Name, target).CombinedOutput()
	if err != nil {
		return fmt.Errorf("pactl set-card-profile: %w: %s", err, strings.TrimSpace(string(out)))
	}
	b.log.Info("switched audio profile", "card", card.Name, "profile", target)
	return nil
}
