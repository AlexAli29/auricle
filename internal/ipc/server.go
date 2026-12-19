package ipc

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"sync"

	"github.com/AlexAli29/auricle/internal/branding"
)

// Handler executes one IPC method. It returns the result payload or an *Error.
type Handler func(ctx context.Context, params json.RawMessage) (any, *Error)

// Server accepts local clients, dispatches method calls, and broadcasts
// events. Slow clients never block the daemon: each client has a bounded
// outbox and is disconnected if it overflows.
type Server struct {
	log      *slog.Logger
	handlers map[string]Handler

	// snapshot returns the current full state for newly connected clients.
	snapshot func() any

	mu      sync.Mutex
	clients map[*client]struct{}
}

type clientKey struct{}

type client struct {
	conn     net.Conn
	outbox   chan []byte
	skipHead bool // protected by Server.mu
}

// SocketPath returns the daemon control socket path.
func SocketPath() string {
	dir := os.Getenv("XDG_RUNTIME_DIR")
	if dir == "" {
		dir = "/run/user/" + strconv.Itoa(os.Getuid())
	}
	return filepath.Join(dir, branding.SocketDir, branding.SocketName)
}

// NewServer creates a server. snapshot provides the state pushed to clients
// on connect.
func NewServer(log *slog.Logger, snapshot func() any) *Server {
	s := &Server{
		log:      log,
		handlers: make(map[string]Handler),
		snapshot: snapshot,
		clients:  make(map[*client]struct{}),
	}
	// Existing clients keep receiving motion by default. A status panel
	// should not have to wake up for every head movement.
	s.Handle("set_head_events", func(ctx context.Context, params json.RawMessage) (any, *Error) {
		var p struct {
			Enabled *bool `json:"enabled"`
		}
		c, _ := ctx.Value(clientKey{}).(*client)
		if c == nil || json.Unmarshal(params, &p) != nil || p.Enabled == nil {
			return nil, &Error{Code: CodeBadRequest, Message: "enabled is required"}
		}
		s.mu.Lock()
		c.skipHead = !*p.Enabled
		s.mu.Unlock()
		return nil, nil
	})
	return s
}

// Handle registers a method.
func (s *Server) Handle(method string, h Handler) { s.handlers[method] = h }

// Run listens on the control socket until ctx is cancelled.
func (s *Server) Run(ctx context.Context) error {
	path := SocketPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("creating socket dir: %w", err)
	}
	// Remove a stale socket from a previous run. A second live daemon would
	// steal the socket; the systemd unit prevents concurrent instances.
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("removing stale socket: %w", err)
	}
	ln, err := net.Listen("unix", path)
	if err != nil {
		return fmt.Errorf("listening on %s: %w", path, err)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		ln.Close()
		return fmt.Errorf("restricting socket mode: %w", err)
	}
	s.log.Info("IPC listening", "socket", path)

	go func() {
		<-ctx.Done()
		ln.Close()
	}()
	defer os.Remove(path)

	for {
		conn, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return fmt.Errorf("accepting IPC client: %w", err)
		}
		go s.serveClient(ctx, conn)
	}
}

// Broadcast pushes an event to every connected client.
func (s *Server) Broadcast(event string, data any) {
	raw, err := json.Marshal(Event{Event: event, Data: data})
	if err != nil {
		s.log.Error("encoding event", "event", event, "err", err)
		return
	}
	raw = append(raw, '\n')
	s.mu.Lock()
	defer s.mu.Unlock()
	for c := range s.clients {
		if c.skipHead && event == "head" {
			continue
		}
		select {
		case c.outbox <- raw:
		default:
			// Client hopelessly behind; drop it. Closing the conn (not
			// just the outbox) unblocks its reader so the fd is released
			// and the peer sees the disconnect instead of hanging.
			close(c.outbox)
			delete(s.clients, c)
			c.conn.Close()
		}
	}
}

// Send delivers a private event only to the client that owns a handler
// context. In particular workout samples must not enter Broadcast.
func (s *Server) Send(ctx context.Context, event string, data any) {
	c, _ := ctx.Value(clientKey{}).(*client)
	if c == nil || ctx.Err() != nil {
		return
	}
	s.enqueue(c, Event{Event: event, Data: data})
}

func (s *Server) serveClient(ctx context.Context, conn net.Conn) {
	c := &client{conn: conn, outbox: make(chan []byte, 256)}
	ctx, cancel := context.WithCancel(context.WithValue(ctx, clientKey{}, c))
	defer cancel()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()

	// Snapshot and registration happen under one lock so no broadcast can
	// fall between them (it would be missing from both the snapshot and
	// the outbox).
	s.mu.Lock()
	if snap := s.snapshot(); snap != nil {
		if raw, err := json.Marshal(Event{Event: "state", Data: snap}); err == nil {
			c.outbox <- append(raw, '\n')
		}
	}
	s.clients[c] = struct{}{}
	s.mu.Unlock()

	defer func() {
		s.mu.Lock()
		if _, live := s.clients[c]; live {
			close(c.outbox)
			delete(s.clients, c)
		}
		s.mu.Unlock()
		conn.Close()
	}()

	// Writer: single goroutine owns the connection's write side.
	go func() {
		defer conn.Close()
		for raw := range c.outbox {
			if _, err := conn.Write(raw); err != nil {
				return
			}
		}
	}()

	scanner := bufio.NewScanner(conn)
	scanner.Buffer(make([]byte, 0, 64*1024), 256*1024)
	for scanner.Scan() {
		line := scanner.Bytes()
		if len(line) == 0 {
			continue
		}
		var req Request
		if err := json.Unmarshal(line, &req); err != nil {
			s.reply(c, Response{Error: &Error{Code: CodeBadRequest, Message: "invalid JSON: " + err.Error()}})
			continue
		}
		s.dispatch(ctx, c, req)
	}
	if err := scanner.Err(); err != nil && !errors.Is(err, net.ErrClosed) {
		s.log.Debug("IPC client read ended", "err", err)
	}
}

func (s *Server) dispatch(ctx context.Context, c *client, req Request) {
	h, ok := s.handlers[req.Method]
	if !ok {
		s.reply(c, Response{ID: req.ID, Error: &Error{
			Code: CodeUnknownMethod, Message: "unknown method " + strconv.Quote(req.Method)}})
		return
	}
	result, herr := h(ctx, req.Params)
	if herr != nil {
		s.reply(c, Response{ID: req.ID, Error: herr})
		return
	}
	if result == nil {
		result = struct{}{}
	}
	s.reply(c, Response{ID: req.ID, Result: result})
}

func (s *Server) reply(c *client, resp Response) {
	s.enqueue(c, resp)
}

func (s *Server) enqueue(c *client, msg any) {
	raw, err := json.Marshal(msg)
	if err != nil {
		s.log.Error("encoding response", "err", err)
		return
	}
	raw = append(raw, '\n')
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, live := s.clients[c]; !live {
		return
	}
	select {
	case c.outbox <- raw:
	default:
		close(c.outbox)
		delete(s.clients, c)
		c.conn.Close()
	}
}
