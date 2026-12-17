package audio

import (
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

// BlueZSink resolves the selected accessory to a playback node, never the
// user's default speakers or a Bluetooth capture source.
func BlueZSink(ctx context.Context, address string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "pw-dump").Output()
	if err != nil {
		return "", fmt.Errorf("listing PipeWire sinks: %w", err)
	}
	return sinkFromDump(out, address)
}

func sinkFromDump(data []byte, address string) (string, error) {
	var objects []pwObject
	if err := json.Unmarshal(data, &objects); err != nil {
		return "", err
	}
	var output string
	prefix := "BLUEZ_OUTPUT." + addrToken(address)
	for _, obj := range objects {
		props := obj.Info.Props
		if address == "" || props["media.class"] != "Audio/Sink" || !strings.HasSuffix(obj.Type, "Interface:Node") {
			continue
		}
		name, _ := props["node.name"].(string)
		addr, _ := props["api.bluez5.address"].(string)
		upper := strings.ToUpper(name)
		if (addr != "" && !strings.EqualFold(address, addr)) || (upper != prefix && !strings.HasPrefix(upper, prefix+".")) {
			continue
		}
		if output != "" {
			return "", fmt.Errorf("multiple PipeWire Bluetooth outputs for %s", address)
		}
		output = name
	}
	if output != "" {
		return output, nil
	}
	return "", fmt.Errorf("no PipeWire Bluetooth output for %s", address)
}
