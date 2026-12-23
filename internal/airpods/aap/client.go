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
	pro3   bool
	warm   bool

	writeMu     sync.Mutex
	lastRefresh atomic.Int64 // unix ms of the last accepted RequestRefresh
	motion      bool         // protected by writeMu
}

// Dial opens the L2CAP control channel to the device (which must already be
// classic-connected via BlueZ) and performs the protocol handshake.
func Dial(ctx context.Context, address string, log *slog.Logger, pro3 bool) (*Client, error) {
	return dial(ctx, address, log, pro3, false)
}

// ReadbackSession reopens the Pro 3 control channel on an already active
// audio connection. Ordinary connects and error retries use Dial instead.
func ReadbackSession(ctx context.Context, address string, log *slog.Logger) (*Client, error) {
	ctx, cancel := context.WithTimeout(ctx, 2500*time.Millisecond)
	defer cancel()
	return dial(ctx, address, log, true, true)
}

func dial(ctx context.Context, address string, log *slog.Logger, pro3, warm bool) (*Client, error) {
	mac, err := parseMAC(address)
	if err != nil {
		return nil, err
	}
	fd, err := unix.Socket(unix.AF_BLUETOOTH, unix.SOCK_SEQPACKET|unix.SOCK_CLOEXEC|unix.SOCK_NONBLOCK, unix.BTPROTO_L2CAP)
	if err != nil {
		return nil, fmt.Errorf("creating L2CAP socket: %w", err)
	}
	if pro3 {
		if err := requestLinkSecurity(fd); err != nil {
			unix.Close(fd)
			return nil, fmt.Errorf("requesting paired link security: %w", err)
		}
		if err := requestSensorMTU(fd); err != nil {
			// Battery and controls still work at the default receive MTU.
			log.Warn("cannot request L2CAP sensor MTU", "err", err)
		}
	}
	sa := &unix.SockaddrL2{PSM: PSM, Addr: mac, AddrType: unix.BDADDR_BREDR}

	connectCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := connect(connectCtx, fd, sa); err != nil {
		unix.Close(fd)
		return nil, fmt.Errorf("connecting to AAP channel (PSM %#x): %w", PSM, err)
	}
	c := NewClient(os.NewFile(uintptr(fd), "l2cap:"+address), log)
	c.pro3 = pro3
	c.warm = warm
	if err := c.init(ctx, pro3); err != nil {
		c.file.Close()
		return nil, err
	}
	return c, nil
}

// NewClient takes ownership of an already connected, nonblocking packet
// transport. Dial also negotiates features before returning the client.
func NewClient(file *os.File, log *slog.Logger) *Client {
	return &Client{file: file, log: log, events: make(chan Event, 32)}
}

// Non-blocking connect keeps the fd owned by this goroutine, including
// during cancellation. Closing an fd from another goroutine does not
// reliably interrupt a blocking Bluetooth connect on Linux.
func connect(ctx context.Context, fd int, sa unix.Sockaddr) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := unix.Connect(fd, sa); err != unix.EINPROGRESS && err != unix.EINTR {
		return err
	}
	fds := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLOUT}}
	for ctx.Err() == nil {
		n, err := unix.Poll(fds, 100)
		if err == unix.EINTR {
			continue
		}
		if err != nil {
			return err
		}
		if n == 0 {
			continue
		}
		status, err := unix.GetsockoptInt(fd, unix.SOL_SOCKET, unix.SO_ERROR)
		if err != nil {
			return err
		}
		if status != 0 {
			return unix.Errno(status)
		}
		if fds[0].Revents&unix.POLLOUT == 0 {
			return unix.ECONNABORTED
		}
		return ctx.Err()
	}
	return ctx.Err()
}

// init sends the handshake and subscription sequence. The gaps between
// packets matter: firmware ignores commands that arrive before it has
// processed the handshake (observed behavior; matches other implementations).
func (c *Client) init(ctx context.Context, pro3 bool) error {
	hello := Handshake()
	gap := 300 * time.Millisecond
	if c.warm {
		gap = 100 * time.Millisecond
	}
	if pro3 {
		// AACP 1.3 service 4 publishes the extended sensor descriptors.
		hello[6] = 3
	}
	for i, pkt := range [][]byte{hello, SetSpecificFeatures(), RequestNotifications(), HostCapabilities()} {
		if i > 0 {
			select {
			case <-time.After(gap):
			case <-ctx.Done():
				return ctx.Err()
			}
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
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer close(c.events)
	defer c.file.Close()

	stop := context.AfterFunc(ctx, func() {
		// Do not let a blocked writer delay cancellation.
		if c.pro3 && c.writeMu.TryLock() {
			if c.motion {
				if err := c.writeLocked(HeadTrackingStop(), 100*time.Millisecond); err != nil {
					c.log.Debug("stopping motion on disconnect", "err", err)
				}
			}
			c.writeMu.Unlock()
		}
		// Unblocks the pending read.
		c.file.Close()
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
		// A socket can remain open but silent after suspend or multipoint
		// handover. Allow three missed five-second refreshes, then redial.
		timeout := 18 * time.Second
		if first && c.warm {
			timeout = 2 * time.Second
		}
		if err := c.file.SetReadDeadline(time.Now().Add(timeout)); err != nil {
			// Cancellation can close the socket before Read starts.
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return fmt.Errorf("AAP read deadline: %w", err)
		}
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
		arrived := time.Now()
		ev, err := Parse(buf[:n])
		if err != nil {
			c.log.Debug("ignoring malformed AAP frame", "err", err)
			continue
		}
		if ev == nil {
			continue
		}
		if ev.Head != nil {
			ev.Head.ReceivedAt = arrived
		}
		if ev.Heart != nil {
			ev.Heart.ReceivedAt = arrived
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
	if c.pro3 && mode == NoiseModeAdaptive {
		// A Pro 3 can forget the feature mask while the audio link stays up.
		// Refresh it before the write. The resulting report is the old mode.
		if err := c.RequestMode(); err != nil {
			return err
		}
	}
	return c.send(SetNoiseMode(mode))
}

// RequestMode prompts a fresh listening-mode report on AirPods Pro 3.
// Repeating the ordinary notification subscription only refreshes batteries.
func (c *Client) RequestMode() error {
	return c.send(SetSpecificFeatures())
}

// SetBoolSetting toggles a boolean device setting (e.g. conversation
// awareness, ear detection).
func (c *Client) SetBoolSetting(identifier byte, enabled bool) error {
	return c.send(SetBoolSetting(identifier, enabled))
}

// SetHeadTracking requests motion. Only fresh reports confirm a stream.
// Pro 3 can keep streaming across control-channel reconnects.
func (c *Client) SetHeadTracking(enabled bool) error {
	packet := HeadTrackingStop()
	if enabled {
		packet = HeadTrackingStart()
	} else if !c.pro3 {
		packet = legacyHeadTrackingStop()
	}
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	if err := c.writeLocked(packet, 5*time.Second); err != nil {
		return err
	}
	c.motion = enabled
	return nil
}

// SetHeartRate configures the interval of the advertised optical service.
// Do not override the owner's persistent HRM privacy setting (0x30).
func (c *Client) SetHeartRate(service byte, enabled bool) error {
	pkt, err := heartRateFrame(service, enabled)
	if err != nil {
		return err
	}
	return c.send(pkt)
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
	return c.writeLocked(pkt, 5*time.Second)
}

func (c *Client) writeLocked(pkt []byte, timeout time.Duration) error {
	if err := c.file.SetWriteDeadline(time.Now().Add(timeout)); err != nil {
		return err
	}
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
