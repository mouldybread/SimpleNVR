package esphome

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"sync"
	"time"

	"simplenvr/internal/esphome/proto"
)

// The ESPHome release this server follows, and the API version that release
// reports. See docs/design/esphome.md. It must not report 1.20.
const (
	ESPHomeVersion  = "2026.11.3"
	APIVersionMajor = 1
	APIVersionMinor = 19
)

// ErrEncryptionRequired is returned by Run when plaintext is not allowed. Until the
// Noise handshake exists (CP6) the server speaks plaintext only, so it refuses to
// run unless the caller allows plaintext on purpose.
var ErrEncryptionRequired = errors.New("esphome: encryption is required and not available yet; plaintext is not allowed")

// Config is the server configuration. Zero values get defaults.
type Config struct {
	Addr           string // default ":6053"
	Identity       Identity
	AllowPlaintext bool
	MaxClients     int           // default 4
	HelloTimeout   time.Duration // time to send the first message, default 10s
	IdleTimeout    time.Duration // longest quiet time after hello, default 90s
	WriteTimeout   time.Duration // default 10s
	RetryInterval  time.Duration // wait before listening again after an error, default 30s
	Logf           func(format string, args ...any)
}

func (c Config) withDefaults() Config {
	if c.Addr == "" {
		c.Addr = fmt.Sprintf(":%d", DefaultPort)
	}
	if c.MaxClients <= 0 {
		c.MaxClients = 4
	}
	if c.HelloTimeout <= 0 {
		c.HelloTimeout = 10 * time.Second
	}
	if c.IdleTimeout <= 0 {
		c.IdleTimeout = 90 * time.Second
	}
	if c.WriteTimeout <= 0 {
		c.WriteTimeout = 10 * time.Second
	}
	if c.RetryInterval <= 0 {
		c.RetryInterval = 30 * time.Second
	}
	if c.Logf == nil {
		c.Logf = log.Printf
	}
	return c
}

// Server is the ESPHome native API server. In this checkpoint it answers the
// handshake and keeps the connection alive; it has no entities yet. Each connection
// is served by one goroutine that is also the only writer to it. A later checkpoint
// that pushes state from other goroutines must add a write lock.
type Server struct {
	cfg Config

	mu     sync.Mutex
	ln     net.Listener
	conns  map[net.Conn]struct{}
	closed bool

	ready     chan struct{}
	readyOnce sync.Once
}

// New returns a Server. Call Run once.
func New(cfg Config) *Server {
	return &Server{cfg: cfg.withDefaults(), conns: make(map[net.Conn]struct{}), ready: make(chan struct{})}
}

// Ready is closed when the server is listening.
func (s *Server) Ready() <-chan struct{} { return s.ready }

// Addr is the address the server listens on, or nil before Ready.
func (s *Server) Addr() net.Addr {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ln == nil {
		return nil
	}
	return s.ln.Addr()
}

func (s *Server) logf(format string, args ...any) { s.cfg.Logf(format, args...) }

// Run listens and serves until ctx is cancelled, then closes the listener and every
// connection and waits for them. A busy port is retried every RetryInterval. Run
// returns nil after a normal stop.
func (s *Server) Run(ctx context.Context) error {
	if !s.cfg.AllowPlaintext {
		return ErrEncryptionRequired
	}
	if err := s.cfg.Identity.validate(); err != nil {
		return err
	}
	ln := s.listen(ctx)
	if ln == nil {
		return nil
	}
	s.mu.Lock()
	s.ln = ln
	s.mu.Unlock()
	s.readyOnce.Do(func() { close(s.ready) })
	stop := context.AfterFunc(ctx, func() {
		ln.Close()
		s.closeAll()
	})
	defer stop()

	var wg sync.WaitGroup
	slots := make(chan struct{}, s.cfg.MaxClients)
	for {
		c, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
				break
			}
			s.logf("ESPHome API: accept failed: %v", err)
			select {
			case <-time.After(100 * time.Millisecond):
			case <-ctx.Done():
			}
			continue
		}
		select {
		case slots <- struct{}{}:
		default:
			c.Close()
			s.logf("ESPHome API: refused a connection, too many clients")
			continue
		}
		if !s.track(c) {
			c.Close()
			<-slots
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { <-slots }()
			defer s.untrack(c)
			defer c.Close()
			s.serve(c)
		}()
	}
	stop()
	s.closeAll()
	wg.Wait()
	return nil
}

// listen keeps trying until the port is free or ctx is cancelled (then it returns nil).
func (s *Server) listen(ctx context.Context) net.Listener {
	for {
		if ctx.Err() != nil {
			return nil
		}
		ln, err := net.Listen("tcp", s.cfg.Addr)
		if err == nil {
			return ln
		}
		s.logf("ESPHome API: cannot listen on %s: %v; trying again in %s", s.cfg.Addr, err, s.cfg.RetryInterval)
		select {
		case <-time.After(s.cfg.RetryInterval):
		case <-ctx.Done():
			return nil
		}
	}
}

func (s *Server) track(c net.Conn) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return false
	}
	s.conns[c] = struct{}{}
	return true
}

func (s *Server) untrack(c net.Conn) {
	s.mu.Lock()
	delete(s.conns, c)
	s.mu.Unlock()
}

// closeAll takes a snapshot under the lock and closes outside it.
func (s *Server) closeAll() {
	s.mu.Lock()
	s.closed = true
	conns := make([]net.Conn, 0, len(s.conns))
	for c := range s.conns {
		conns = append(conns, c)
	}
	s.mu.Unlock()
	for _, c := range conns {
		c.Close()
	}
}

func (s *Server) send(c net.Conn, m proto.Message) error {
	body, err := m.Marshal()
	if err != nil {
		return err
	}
	frame, err := proto.AppendFrame(nil, m.ID(), body)
	if err != nil {
		return err
	}
	_ = c.SetWriteDeadline(time.Now().Add(s.cfg.WriteTimeout))
	_, err = c.Write(frame)
	return err
}

func (s *Server) deviceInfo() *proto.DeviceInfoResponse {
	return &proto.DeviceInfoResponse{
		Name:           s.cfg.Identity.Name,
		MACAddress:     s.cfg.Identity.MAC,
		ESPHomeVersion: ESPHomeVersion,
		Model:          "SimpleNVR",
		Manufacturer:   "SimpleNVR",
		FriendlyName:   "SimpleNVR",
	}
}

// serve runs one connection. Before the first HelloRequest a client can do nothing
// and is closed after HelloTimeout. After it, unknown message types are ignored, as
// an ESPHome device does, and every known message must decode or the connection is
// closed.
func (s *Server) serve(c net.Conn) {
	br := bufio.NewReader(c)
	helloDone := false
	_ = c.SetReadDeadline(time.Now().Add(s.cfg.HelloTimeout))
	for {
		if helloDone {
			_ = c.SetReadDeadline(time.Now().Add(s.cfg.IdleTimeout))
		}
		typ, payload, err := proto.ReadFrame(br)
		if err != nil {
			var ne net.Error
			if !errors.Is(err, io.EOF) && !errors.Is(err, net.ErrClosed) && !(errors.As(err, &ne) && ne.Timeout()) {
				s.logf("ESPHome API: closing %s: %v", c.RemoteAddr(), err)
			}
			return
		}
		msg := proto.New(typ)
		if msg == nil {
			if !helloDone {
				return
			}
			continue
		}
		if err := msg.Unmarshal(payload); err != nil {
			s.logf("ESPHome API: closing %s: bad message %d: %v", c.RemoteAddr(), typ, err)
			return
		}
		if !helloDone {
			req, ok := msg.(*proto.HelloRequest)
			if !ok {
				return
			}
			helloDone = true
			s.logf("ESPHome API: client %s connected (%q, API %d.%d)", c.RemoteAddr(), req.ClientInfo, req.APIVersionMajor, req.APIVersionMinor)
			resp := &proto.HelloResponse{
				APIVersionMajor: APIVersionMajor,
				APIVersionMinor: APIVersionMinor,
				ServerInfo:      ESPHomeVersion + " (SimpleNVR)",
				Name:            s.cfg.Identity.Name,
			}
			if err := s.send(c, resp); err != nil {
				return
			}
			continue
		}
		var sendErr error
		switch msg.(type) {
		case *proto.PingRequest:
			sendErr = s.send(c, &proto.PingResponse{})
		case *proto.DisconnectRequest:
			_ = s.send(c, &proto.DisconnectResponse{})
			return
		case *proto.DisconnectResponse:
			return
		case *proto.DeviceInfoRequest:
			sendErr = s.send(c, s.deviceInfo())
		case *proto.ListEntitiesRequest:
			sendErr = s.send(c, &proto.ListEntitiesDoneResponse{})
		case *proto.DeviceCapabilitiesRequest:
			sendErr = s.send(c, &proto.DeviceCapabilitiesResponse{})
		}
		if sendErr != nil {
			return
		}
	}
}
