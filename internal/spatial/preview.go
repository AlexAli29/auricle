package spatial

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

const sampleRate = 48000

type frame [2]float64

// cue makes a short, tapered two-note test at low level, with a silence
// interval between sides to make channel swaps easy to distinguish.
func cue(kind string) []frame {
	length := sampleRate / 2
	if kind == "demo" || kind == "ab" {
		length *= 2
	}
	out := make([]frame, length)
	for i := range out {
		channel := i / (sampleRate / 2)
		if kind == "right" {
			channel = 1
		}
		t := float64(i%(sampleRate/2)) / sampleRate
		if t < 0.04 || t > 0.42 {
			continue
		}
		phase := 2 * math.Pi * (440 + float64(channel)*220) * (t - 0.04)
		envelope := math.Sin((t - 0.04) * math.Pi / 0.38)
		out[i][channel] = 0.05 * envelope * envelope * (math.Sin(phase) + 0.35*math.Sin(2*phase) + 0.15*math.Sin(5*phase))
	}
	return out
}

// readFIR accepts only the fixed, canonical PCM16 WAVs we generated locally.
func readFIR(path string) ([]frame, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if info.Size() < 48 || info.Size() > 44+8192*4 || info.Size()%4 != 0 {
		return nil, errors.New("invalid HRIR length")
	}
	data := make([]byte, info.Size())
	if _, err := file.ReadAt(data, 0); err != nil {
		return nil, err
	}
	le := binary.LittleEndian
	if string(data[0:4]) != "RIFF" || string(data[8:16]) != "WAVEfmt " || le.Uint16(data[20:]) != 1 || le.Uint16(data[22:]) != 2 || le.Uint32(data[24:]) != sampleRate || le.Uint16(data[34:]) != 16 || string(data[36:40]) != "data" {
		return nil, errors.New("invalid HRIR format")
	}
	out := make([]frame, (len(data)-44)/4)
	for i := range out {
		for ear := range 2 {
			out[i][ear] = float64(int16(le.Uint16(data[44+i*4+ear*2:]))) / 32768
		}
	}
	return out, nil
}

func energy(samples []frame) float64 {
	sum := 0.0
	for _, f := range samples {
		sum += f[0]*f[0] + f[1]*f[1]
	}
	return sum
}

// compare renders a fixed ±30° reference offline. RMS matching takes place
// on these known cues only, never by changing a device's volume or the live mix.
func compare(ctx context.Context, bank string, dry []frame) ([]frame, error) {
	wet := make([]frame, len(dry))
	for channel, file := range []string{"030.wav", "330.wav"} {
		taps, err := readFIR(filepath.Join(bank, file))
		if err != nil {
			return nil, err
		}
		for i, source := range dry {
			if i%1024 == 0 && ctx.Err() != nil {
				return nil, ctx.Err()
			}
			if source[channel] == 0 {
				continue
			}
			for n, tap := range taps[:min(len(taps), len(wet)-i)] {
				wet[i+n][0] += tap[0] * source[channel]
				wet[i+n][1] += tap[1] * source[channel]
			}
		}
	}
	power := energy(wet)
	if power == 0 {
		return nil, errors.New("silent HRTF response")
	}
	gain := math.Sqrt(energy(dry) / power)
	for i := range wet {
		for ear := range 2 {
			wet[i][ear] *= gain
		}
	}
	return append(append(dry, make([]frame, sampleRate/4)...), wet...), nil
}

// PlayTest ties the validated output to the graph snapshot. A concurrent
// selection must not redirect a test to another device.
func (c *Controller) PlayTest(ctx context.Context, kind, expectedOutput string) error {
	if !c.preview.TryLock() {
		return errors.New("another audio test is playing")
	}
	defer c.preview.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	c.mu.Lock()
	output, bank := c.opts.Output, c.bank
	if output == "" || output != expectedOutput || !c.activeLocked() {
		c.mu.Unlock()
		return errors.New("enable spatial audio on a connected Bluetooth sink first")
	}
	c.cancelPreview = cancel
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		c.cancelPreview = nil
		c.mu.Unlock()
	}()
	frames := cue(kind)
	switch kind {
	case "demo":
		output = SinkName
	case "left", "right":
	case "ab":
		var err error
		frames, err = compare(ctx, bank, frames)
		if err != nil {
			return err
		}
	default:
		return errors.New("unknown audio test")
	}
	data := make([]byte, len(frames)*4)
	for i, f := range frames {
		for ear, v := range f {
			if math.Abs(v) > 0.15 {
				return errors.New("test signal exceeds headroom")
			}
			binary.LittleEndian.PutUint16(data[i*4+ear*2:], uint16(int16(math.Round(v*32767))))
		}
	}
	cmd := exec.CommandContext(ctx, "pw-play", "--raw", "--channels", "2", "--rate", "48000", "--format", "s16", "--target", output,
		"--properties", `{"node.dont-fallback":true,"node.follow-default-target":false,"node.dont-reconnect":true}`, "-")
	cmd.Stdin = bytes.NewReader(data)
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("playing audio test: %w", err)
	}
	return nil
}
