package ipc

import (
	"context"
	"encoding/json"
	"log/slog"
	"net"
	"testing"
	"time"
)

func TestHeadEventsArePerConnection(t *testing.T) {
	s := NewServer(slog.Default(), func() any { return FullState{DaemonVersion: "2.2.0"} })
	connect := func() (net.Conn, *json.Decoder) {
		server, peer := net.Pipe()
		t.Cleanup(func() { peer.Close() })
		peer.SetDeadline(time.Now().Add(3 * time.Second))
		go s.serveClient(t.Context(), server)
		in := json.NewDecoder(peer)
		var first Event
		if err := in.Decode(&first); err != nil || first.Event != "state" {
			t.Fatalf("initial state: %v, %v", first, err)
		}
		return peer, in
	}
	panel, p := connect()
	_, g := connect()
	filter := func(enabled any, wantError bool) {
		if err := json.NewEncoder(panel).Encode(map[string]any{"id": 3, "method": "set_head_events", "params": map[string]any{"enabled": enabled}}); err != nil {
			t.Fatal(err)
		}
		var resp Response
		if err := p.Decode(&resp); err != nil || resp.ID != 3 || (resp.Error != nil) != wantError {
			t.Fatalf("filter reply: %+v, %v", resp, err)
		}
	}
	expect := func(d *json.Decoder, event string) {
		var got Event
		if err := d.Decode(&got); err != nil || got.Event != event {
			t.Fatalf("want %s, got %v: %v", event, got, err)
		}
	}
	filter(false, false)
	filter(nil, true)
	s.Broadcast("head", nil)
	s.Broadcast("state", nil)
	expect(p, "state")
	expect(g, "head")
	expect(g, "state")
	filter(true, false)
	s.Broadcast("head", nil)
	expect(p, "head")
	if _, err := s.handlers["set_head_events"](context.Background(), nil); err == nil {
		t.Fatal("missing connection accepted")
	}
}
