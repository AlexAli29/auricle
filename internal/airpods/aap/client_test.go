package aap

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestCancelPendingSession(t *testing.T) {
	pair, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_NONBLOCK|unix.SOCK_SEQPACKET, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(pair[1])
	c := &Client{file: os.NewFile(uintptr(pair[0]), "test"), events: make(chan Event), log: slog.Default()}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- c.Run(ctx) }()
	if _, err := unix.Write(pair[1], SetNoiseMode(NoiseModeANC)); err != nil {
		t.Fatal(err)
	}
	select {
	case ev := <-c.Events():
		if ev.Setting == nil {
			t.Fatal("missing mode")
		}
	case <-time.After(time.Second):
		t.Fatal("read stalled")
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("cancel: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("cancellation stalled")
	}
}

func TestPrecancelledDial(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if !errors.Is(connect(ctx, -1, nil), context.Canceled) {
		t.Fatal("attempted cancelled connection")
	}
}
