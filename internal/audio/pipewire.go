package audio

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os/exec"
	"strconv"
	"strings"
)

// pipewireBackend drives PipeWire via pw-dump (inspection) and wpctl
// (profile switching).
type pipewireBackend struct {
	log *slog.Logger
}

func (*pipewireBackend) name() string { return "pipewire" }

// pwObject is the subset of pw-dump output we need.
type pwObject struct {
	ID   int    `json:"id"`
	Type string `json:"type"`
	Info struct {
		Props  map[string]any `json:"props"`
		Params struct {
			Profile []struct {
				Index int    `json:"index"`
				Name  string `json:"name"`
			} `json:"Profile"`
			EnumProfile []struct {
				Index int    `json:"index"`
				Name  string `json:"name"`
			} `json:"EnumProfile"`
		} `json:"params"`
	} `json:"info"`
}

func (b *pipewireBackend) device(ctx context.Context, address string) (*pwObject, error) {
	out, err := exec.CommandContext(ctx, "pw-dump").Output()
	if err != nil {
		return nil, fmt.Errorf("pw-dump: %w", err)
	}
	var objects []pwObject
	if err := json.Unmarshal(out, &objects); err != nil {
		return nil, fmt.Errorf("parsing pw-dump output: %w", err)
	}
	token := addrToken(address)
	upper := strings.ToUpper(address)
	for i := range objects {
		o := &objects[i]
		if !strings.HasSuffix(o.Type, "Interface:Device") {
			continue
		}
		addr, _ := o.Info.Props["api.bluez5.address"].(string)
		name, _ := o.Info.Props["device.name"].(string)
		if strings.EqualFold(addr, upper) || strings.Contains(name, token) {
			return o, nil
		}
	}
	return nil, fmt.Errorf("no PipeWire device for %s", address)
}

func (b *pipewireBackend) current(ctx context.Context, address string) (Profile, error) {
	dev, err := b.device(ctx, address)
	if err != nil {
		return ProfileUnknown, err
	}
	if len(dev.Info.Params.Profile) == 0 {
		return ProfileUnknown, fmt.Errorf("device %d has no active profile", dev.ID)
	}
	return classifyProfile(dev.Info.Params.Profile[0].Name), nil
}

func (b *pipewireBackend) set(ctx context.Context, address string, p Profile) error {
	dev, err := b.device(ctx, address)
	if err != nil {
		return err
	}
	target := -1
	targetName := ""
	for _, ep := range dev.Info.Params.EnumProfile {
		if classifyProfile(ep.Name) != p || ep.Name == "off" {
			continue
		}
		// Prefer the generic profile (shortest name) over codec variants.
		if target == -1 || len(ep.Name) < len(targetName) {
			target, targetName = ep.Index, ep.Name
		}
	}
	if target == -1 {
		return fmt.Errorf("device %s offers no %s profile", address, p)
	}
	out, err := exec.CommandContext(ctx, "wpctl", "set-profile",
		strconv.Itoa(dev.ID), strconv.Itoa(target)).CombinedOutput()
	if err != nil {
		return fmt.Errorf("wpctl set-profile: %w: %s", err, strings.TrimSpace(string(out)))
	}
	b.log.Info("switched audio profile", "device", dev.ID, "profile", targetName)
	return nil
}
