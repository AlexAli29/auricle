package audio

import "testing"

func TestSinkFromDump(t *testing.T) {
	data := []byte(`[
        {"type":"PipeWire:Interface:Node","info":{"props":{"node.name":"bluez_output.AA_BB.1","media.class":"Audio/Source"}}},
        {"type":"PipeWire:Interface:Node","info":{"props":{"node.name":"bluez_output.AA_BBCC.1","media.class":"Audio/Sink"}}},
        {"type":"PipeWire:Interface:Node","info":{"props":{"node.name":"bluez_output.AA_BB.2","api.bluez5.address":"CC:DD","media.class":"Audio/Sink"}}},
        {"type":"PipeWire:Interface:Node","info":{"props":{"node.name":"bluez_output.AA_BB.3","media.class":"Audio/Sink"}}}
    ]`)
	if got, err := sinkFromDump(data, "aa:bb"); err != nil || got != "bluez_output.AA_BB.3" {
		t.Fatalf("node %q: %v", got, err)
	}
	for _, addr := range []string{"", "AA", "ZZ:YY"} {
		if got, err := sinkFromDump(data, addr); err == nil {
			t.Errorf("%s: unexpected %s", addr, got)
		}
	}
}
