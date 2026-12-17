package desktop

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/AlexAli29/auricle/internal/airpods/aap"
	"github.com/AlexAli29/auricle/internal/ipc"
)

type preferences struct {
	BatteryHistory bool                          `json:"battery_history"`
	HUD            bool                          `json:"hud"`
	Profiles       map[string]map[string]profile `json:"profiles"`
}

type profile struct {
	Auto    bool   `json:"auto"`
	App     string `json:"app"`
	Noise   string `json:"noise"`
	Profile string `json:"profile"`
}

func dataDirectory() (string, error) {
	root := os.Getenv("XDG_DATA_HOME")
	if !filepath.IsAbs(root) {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		root = filepath.Join(home, ".local", "share")
	}
	return filepath.Join(root, "auricle", "desktop"), nil
}

func readPreferences() (preferences, error) {
	root, err := dataDirectory()
	if err != nil {
		return preferences{}, err
	}
	raw, err := os.ReadFile(filepath.Join(root, "preferences.json"))
	if errors.Is(err, os.ErrNotExist) {
		return preferences{}, nil
	}
	if err != nil {
		return preferences{}, err
	}
	var p preferences
	if err := json.Unmarshal(raw, &p); err != nil {
		return preferences{}, err
	}
	return p, nil
}

type stream struct {
	Corked     bool              `json:"corked"`
	Properties map[string]string `json:"properties"`
}

// Explicit executable names outrank broad media roles. A live call takes
// precedence over playback, independent of PulseAudio's stream ordering.
func choose(rules map[string]profile, streams []stream) string {
	roles := map[string]string{"Calls": "phone", "Gaming": "game", "Cinema": "video", "Music": "music"}
	best, score := "", 0
	for _, name := range []string{"Calls", "Gaming", "Cinema", "Music", "Focus", "Workout", "Custom"} {
		rule := rules[name]
		if !rule.Auto {
			continue
		}
		for _, s := range streams {
			if s.Corked {
				continue
			}
			p := s.Properties
			rank := 0
			if strings.TrimSpace(rule.App) == "" {
				if role := roles[name]; role != "" && strings.EqualFold(p["media.role"], role) {
					rank = 1
				}
			} else {
				for _, app := range strings.Split(rule.App, ",") {
					app = strings.TrimSpace(app)
					if app != "" && (strings.EqualFold(app, p["application.process.binary"]) ||
						strings.EqualFold(app, p["application.id"]) || strings.EqualFold(app, p["application.name"])) {
						rank = 2
						break
					}
				}
			}
			if rank > 0 && name == "Calls" {
				rank += 2
			}
			if rank > score {
				best, score = name, rank
			}
		}
	}
	return best
}

func (p profile) apply(ctx context.Context, d ipc.DeviceState) error {
	if p.Profile != "" && p.Profile != "hfp" && p.Profile != "a2dp" {
		return errors.New("invalid audio profile")
	}
	if p.Noise != "" {
		if _, err := aap.NoiseModeFromString(p.Noise); err != nil {
			return err
		}
		if !d.Capabilities.NoiseControl ||
			p.Noise == "adaptive" && !d.Capabilities.AdaptiveMode ||
			p.Noise == "off" && d.Settings["allow_off"] == "off" {
			return errors.New("unsupported listening mode")
		}
		if !d.AAPConnected {
			return errors.New("accessory control unavailable")
		}
	}
	var errs []error
	if p.Noise != "" && p.Noise != d.NoiseMode {
		errs = append(errs, command(ctx, "set_noise_mode", map[string]string{"address": d.Address, "mode": p.Noise}))
	}
	if p.Profile != "" && p.Profile != d.AudioProfile {
		errs = append(errs, command(ctx, "set_audio_profile", map[string]string{"address": d.Address, "profile": p.Profile}))
	}
	return errors.Join(errs...)
}

func activeStreams(ctx context.Context) ([]stream, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	var streams []stream
	for _, kind := range []string{"sink-inputs", "source-outputs"} {
		raw, err := exec.CommandContext(ctx, "pactl", "-f", "json", "list", kind).Output()
		if err != nil {
			return nil, fmt.Errorf("listing %s: %w", kind, err)
		}
		var group []stream
		if err := json.Unmarshal(raw, &group); err != nil {
			return nil, err
		}
		streams = append(streams, group...)
	}
	return streams, nil
}

// No polling. The subscription only lives while a paired accessory is online.
// Coalesce bursts caused by changes of audio profile or stream metadata.
func watchAudio(ctx context.Context, changed chan<- struct{}) {
	for ctx.Err() == nil {
		if err := subscribe(ctx, changed); err != nil && ctx.Err() == nil {
			slog.Warn("audio events unavailable", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(5 * time.Second):
		}
	}
}

func signalAudio(changed chan<- struct{}) {
	select {
	case changed <- struct{}{}:
	default:
	}
}

func subscribe(ctx context.Context, changed chan<- struct{}) error {
	cmd := exec.CommandContext(ctx, "pactl", "subscribe")
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	signalAudio(changed)
	scanner := bufio.NewScanner(stdout)
	for scanner.Scan() {
		line := scanner.Text()
		if strings.Contains(line, " on sink-input ") || strings.Contains(line, " on source-output ") {
			signalAudio(changed)
		}
	}
	if scanner.Err() != nil {
		_ = cmd.Process.Kill()
	}
	return errors.Join(scanner.Err(), cmd.Wait())
}
