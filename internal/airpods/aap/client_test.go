package aap

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"os"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestAdaptiveRenegotiatesOnlyOnPro3(t *testing.T) {
	for _, pro3 := range []bool{false, true} {
		pair, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_NONBLOCK|unix.SOCK_SEQPACKET, 0)
		if err != nil {
			t.Fatal(err)
		}
		c := NewClient(os.NewFile(uintptr(pair[0]), "test"), slog.Default())
		c.pro3 = pro3
		defer c.file.Close()
		defer unix.Close(pair[1])
		expect := func(want []byte) {
			t.Helper()
			var buf [64]byte
			n, err := unix.Read(pair[1], buf[:])
			if err != nil || !bytes.Equal(buf[:n], want) {
				t.Fatalf("expected %x, got %x, %v", want, buf, err)
			}
		}
		if err := c.SetNoiseMode(NoiseModeAdaptive); err != nil {
			t.Fatal(err)
		}
		if pro3 {
			expect(SetSpecificFeatures())
		}
		expect(SetNoiseMode(NoiseModeAdaptive))
		if err := c.SetNoiseMode(NoiseModeANC); err != nil {
			t.Fatal(err)
		}
		expect(SetNoiseMode(NoiseModeANC))
	}
}

func TestCancelBeforeReadDeadline(t *testing.T) {
	for _, cancelled := range []bool{false, true} {
		pair, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_NONBLOCK|unix.SOCK_SEQPACKET, 0)
		if err != nil {
			t.Fatal(err)
		}
		defer unix.Close(pair[1])
		client := NewClient(os.NewFile(uintptr(pair[0]), "test"), slog.Default())
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		if cancelled {
			cancel()
		}
		// Reproduce the socket closing between frame delivery and the
		// next deadline without relying on goroutine scheduling.
		if err := client.file.Close(); err != nil {
			t.Fatal(err)
		}
		err = client.Run(ctx)
		if err == nil || errors.Is(err, context.Canceled) != cancelled {
			t.Fatalf("cancelled=%v, got %v", cancelled, err)
		}
	}
}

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

func TestPro3CancellationEndsMotionSubscription(t *testing.T) {
	pair, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_NONBLOCK|unix.SOCK_SEQPACKET, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(pair[1])
	c := NewClient(os.NewFile(uintptr(pair[0]), "test"), slog.Default())
	c.pro3 = true
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- c.Run(ctx) }()
	if err := c.SetHeadTracking(true); err != nil {
		t.Fatal(err)
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("cancellation blocked")
	}
	for _, want := range [][]byte{HeadTrackingStart(), HeadTrackingStop()} {
		var buf [64]byte
		n, err := unix.Read(pair[1], buf[:])
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(buf[:n], want) {
			t.Errorf("expected %x on motion channel, got %x (%v)", want, buf, err)
		}
	}
}
