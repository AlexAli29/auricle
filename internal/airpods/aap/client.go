package aap

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/sys/unix"
)

// Client is one AAP session with a connected device. Create with Dial, then
// call Run to pump events; commands are safe from any goroutine.
type Client struct {
	file   *os.File
	log    *slog.Logger
	events chan Event

	writeMu     sync.Mutex
	lastRefresh atomic.Int64 // unix ms of the last accepted RequestRefresh
}

// Dial opens the L2CAP control channel to the device (which must already be
// classic-connected via BlueZ) and performs the protocol handshake.
func Dial(ctx context.Context, address string, log *slog.Logger) (*Client, error) {
	mac, err := parseMAC(address)
	if err != nil {
		return nil, err
	}
	fd, err := unix.Socket(unix.AF_BLUETOOTH, unix.SOCK_SEQPACKET|unix.SOCK_CLOEXEC, unix.BTPROTO_L2CAP)
	if err != nil {
		return nil, fmt.Errorf("creating L2CAP socket: %w", err)
	}
	sa := &unix.SockaddrL2{PSM: PSM, Addr: mac, AddrType: unix.BDADDR_BREDR}

	// Connect with a hard deadline: a blocking connect() to a sleeping device
	// can hang for a long time otherwise.
	connErr := make(chan error, 1)
	go func() { connErr <- unix.Connect(fd, sa) }()
	connectCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	select {
	case err = <-connErr:
	case <-connectCtx.Done():
		unix.Close(fd)
		// Reap the goroutine. Note: close() does not abort an in-flight
		// blocking connect(2) on Linux — the syscall holds its own file
		// reference — so this wait is bounded by the kernel's BT connect
		// timeout (tens of seconds) in the worst case. Acceptable: it only
		// delays this session's retry loop, never leaks.
		<-connErr
		return nil, fmt.Errorf("connecting to AAP channel: %w", connectCtx.Err())
	}
	if err != nil {
		unix.Close(fd)
		return nil, fmt.Errorf("connecting to AAP channel (PSM %#x): %w", PSM, err)
	}

	// Non-blocking + os.File integrates the fd with the runtime poller, which
	// gives us read deadlines and clean interruption on Close.
	if err := unix.SetNonblock(fd, true); err != nil {
		unix.Close(fd)
		return nil, fmt.Errorf("setting non-blocking: %w", err)
	}
	c := &Client{
		file:   os.NewFile(uintptr(fd), "l2cap:"+address),
		log:    log,
		events: make(chan Event, 32),
	}
	if err := c.init(); err != nil {
		c.file.Close()
		return nil, err
	}
	return c, nil
}

// init sends the handshake and subscription sequence. The gaps between
// packets matter: firmware ignores commands that arrive before it has
// processed the handshake (observed behavior; matches other implementations).
func (c *Client) init() error {
	for i, pkt := range [][]byte{Handshake(), SetSpecificFeatures(), RequestNotifications(), HostCapabilities()} {
		if i > 0 {
			time.Sleep(300 * time.Millisecond)
		}
		if err := c.send(pkt); err != nil {
			return fmt.Errorf("AAP init: %w", err)
		}
	}
	return nil
}

// Events returns the inbound event stream. It is closed when Run returns.
func (c *Client) Events() <-chan Event { return c.events }

// Run reads frames until the context is cancelled or the peer disconnects.
// It always closes the socket and the event channel before returning.
func (c *Client) Run(ctx context.Context) error {
	defer close(c.events)
	defer c.file.Close()

	stop := context.AfterFunc(ctx, func() {
		// Unblocks the pending read.
		c.file.SetReadDeadline(time.Unix(0, 1))
	})
	defer stop()

	// Notification bursts occasionally fail to start; re-request until the
	// first frame arrives (safe at any time per protocol docs).
	gotFirst := make(chan struct{})
	go func() {
		for attempt := range 3 {
			select {
			case <-gotFirst:
				return
			case <-ctx.Done():
				return
			case <-time.After(2 * time.Second):
				if err := c.send(RequestNotifications()); err != nil {
					return
				}
				c.log.Debug("re-sent AAP notification request", "attempt", attempt+1)
			}
		}
	}()

	// The accessory pushes battery/case state on its own sparse schedule;
	// keep a steady refresh cadence so lid-open / stowing / sleeping are
	// reflected within seconds rather than tens of seconds.
	go func() {
		ticker := time.NewTicker(5 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if err := c.RequestRefresh(); err != nil {
					return
				}
			}
		}
	}()

	first := true
	buf := make([]byte, 2048)
	for {
		n, err := c.file.Read(buf)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return fmt.Errorf("AAP channel closed: %w", err)
		}
		if n == 0 {
			return fmt.Errorf("AAP channel closed by peer")
		}
		if first {
			first = false
			close(gotFirst)
		}
		ev, err := Parse(buf[:n])
		if err != nil {
			c.log.Debug("ignoring malformed AAP frame", "err", err, "frame", fmt.Sprintf("%x", buf[:n]))
			continue
		}
		if ev == nil {
			continue
		}
		select {
		case c.events <- *ev:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// SetNoiseMode switches the listening mode.
func (c *Client) SetNoiseMode(mode NoiseMode) error {
	return c.send(SetNoiseMode(mode))
}

// SetBoolSetting toggles a boolean device setting (e.g. conversation
// awareness, ear detection).
func (c *Client) SetBoolSetting(identifier byte, enabled bool) error {
	return c.send(SetBoolSetting(identifier, enabled))
}

// SetHeadTracking is very likely inert, and is kept only because sending it
// is harmless and its absence would be a silent behaviour change if a future
// firmware does honour it.
//
// Measured on AirPods Pro 3 (see docs/PROTOCOL.md): the stream arrives at full
// rate on a fresh session before any request is sent, this request changes
// nothing measurable, and five different stop formulations all failed to end
// it. Callers must not assume the stream follows this call in either
// direction -- treat the sensor as always on and gate on your own state
// instead.
// Streaming costs accessory battery, so it is opt-in.
func (c *Client) SetHeadTracking(enabled bool) error {
	if enabled {
		return c.send(HeadTrackingStart())
	}
	return c.send(HeadTrackingStop())
}

// SetLevelSetting writes a numeric device setting (e.g. tone volume).
func (c *Client) SetLevelSetting(identifier byte, value int) error {
	if !ValidLevel(identifier, value) {
		return fmt.Errorf("invalid setting value %d for %#x", value, identifier)
	}
	return c.send(ControlCommand(identifier, byte(value)))
}

// Rename permanently renames the accessory.
func (c *Client) Rename(name string) error {
	return c.send(Rename(name))
}

// RequestRefresh re-subscribes, prompting the device to resend current
// state. Calls are rate-limited (the response burst is a dozen frames, and
// callers may react to events inside the burst itself).
func (c *Client) RequestRefresh() error {
	// The window only exists to break request/response storms, so keep it
	// short: a user-visible change (lid opened, bud removed) must never
	// have its refresh swallowed.
	const minGap = 300
	now := time.Now().UnixMilli()
	last := c.lastRefresh.Load()
	if now-last < minGap || !c.lastRefresh.CompareAndSwap(last, now) {
		return nil
	}
	return c.send(RequestNotifications())
}

func (c *Client) send(pkt []byte) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	c.file.SetWriteDeadline(time.Now().Add(5 * time.Second))
	if _, err := c.file.Write(pkt); err != nil {
		return fmt.Errorf("writing AAP frame: %w", err)
	}
	return nil
}

// parseMAC converts "AA:BB:CC:DD:EE:FF" to the [6]byte x/sys expects
// (display order; the kernel sockaddr conversion handles endianness).
func parseMAC(s string) ([6]byte, error) {
	var out [6]byte
	parts := strings.Split(s, ":")
	if len(parts) != 6 {
		return out, fmt.Errorf("invalid Bluetooth address %q", s)
	}
	for i, p := range parts {
		v, err := strconv.ParseUint(p, 16, 8)
		if err != nil {
			return out, fmt.Errorf("invalid Bluetooth address %q: %w", s, err)
		}
		out[i] = byte(v)
	}
	return out, nil
}
