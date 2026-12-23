package spatial

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBorrowOnlySelectedOutput(t *testing.T) {
	bin := t.TempDir()
	state := filepath.Join(bin, "default")
	t.Setenv("PATH", bin)
	t.Setenv("ROUTE_FILE", state)
	if err := os.WriteFile(filepath.Join(bin, "pactl"), []byte(`#!/bin/sh
case "$1" in
  get-default-sink) read -r current <"$ROUTE_FILE"; echo "$current";;
  set-default-sink) [ -z "$REJECT" ] || exit 1; echo "$2" >"$ROUTE_FILE";;
  *) exit 1;;
esac
`), 0700); err != nil {
		t.Fatal(err)
	}
	set := func(name string) {
		if err := os.WriteFile(state, []byte(name+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	check := func(name string) {
		t.Helper()
		raw, err := os.ReadFile(state)
		if err != nil || strings.TrimSpace(string(raw)) != name {
			t.Fatalf("default %q, want %s: %v", raw, name, err)
		}
	}
	c := NewController(nil)
	const target = "bluez_output.A.1"
	for _, other := range []string{"speakers", "bluez_output.B.1", SinkName} {
		set(other)
		c.routePlayback(t.Context(), target)
		check(other)
		c.releaseRoute()
		check(other)
	}
	set(target)
	t.Setenv("REJECT", "1")
	c.routePlayback(t.Context(), target)
	check(target)
	if c.defaultOutput || c.previousOutput != "" {
		t.Fatal("claimed failed selection")
	}
	t.Setenv("REJECT", "")
	c.routePlayback(t.Context(), target)
	check(SinkName)
	if !c.defaultOutput {
		t.Fatal("unconfirmed route")
	}
	c.releaseRoute()
	check(target)
	c.routePlayback(t.Context(), target)
	set("manual")
	c.releaseRoute()
	check("manual")
	set(target)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	c.routePlayback(ctx, target)
	check(target)
}
