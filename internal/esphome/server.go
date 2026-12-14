package esphome

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"simplenvr/internal/esphome/noise"
	"simplenvr/internal/esphome/proto"
)

// The ESPHome release this server follows, and the API version that release
// reports. See docs/design/esphome.md. It must not report 1.20.
const (
	ESPHomeVersion  = "2026.11.3"
	APIVersionMajor = 1
	APIVersionMinor = 19
)

// ErrEncryptionRequired is returned by Run when there is no key and plaintext is not
// allowed: the server would have no way to accept a client.
var ErrEncryptionRequired = errors.New("esphome: encryption is required: set a key, or allow plaintext on purpose")

// Config is the server configuration. Zero values get defaults.
type Config struct {
	Addr     string // default ":6053"
	Identity Identity
	// KeySource returns the 32-byte pre-shared key. It is called at the start of every
	// encrypted handshake, so a replaced key is used by the next client with no restart.
	// It must return a new slice each time: the server wipes it when the handshake is
	// done. An error, a key of the wrong size or the all-zero key closes the client
	// without an answer. KeySource wins over Key.
	KeySource func() ([]byte, error)
	// Key is a fixed 32-byte key, for tests. The server hands out copies of it.
	Key []byte
	// AllowPlaintext lets clients connect without encryption, for tests and debugging.
	// With a key and AllowPlaintext both set, the first byte a client sends decides.
	AllowPlaintext bool
	// Advertise announces the device over mDNS once the port is open. Nil means no
	// announcement. A failure is logged and tried again; it never stops the server.
	Advertise          Advertiser
	Backend            Backend       // entities and commands; nil means no entities
	MaxClients         int           // default 4
	HelloTimeout       time.Duration // time to finish the handshake and send the first message, default 10s
	IdleTimeout        time.Duration // longest quiet time after hello, default 90s
	WriteTimeout       time.Duration // default 10s
	RetryInterval      time.Duration // wait before listening or announcing again after an error, default 30s
	PollInterval       time.Duration // how often states are checked for changes, default 5s
	CommandCooldown    time.Duration // ignore switch commands this long after one finished, default 5s
	ListChangeInterval time.Duration // least age of a client's entity list before a change closes it, default 10s
	Logf               func(format string, args ...any)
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
	if c.PollInterval <= 0 {
		c.PollInterval = 5 * time.Second
	}
	if c.CommandCooldown <= 0 {
		c.CommandCooldown = 5 * time.Second
	}
	if c.ListChangeInterval <= 0 {
		c.ListChangeInterval = defaultListChangeInterval
	}
	if c.Logf == nil {
		c.Logf = log.Printf
	}
	return c
}

// Server is the ESPHome native API server. See session.go for what one connection
// does.
type Server struct {
	cfg  Config
	cmds *commandGate
	ctx  context.Context // set by Run before any connection is accepted

	mu     sync.Mutex
	ln     net.Listener
	conns  map[net.Conn]struct{}
	closed bool

	ready     chan struct{}
	readyOnce sync.Once

	// discovery is the state of the mDNS announcement (see mdns.go).
	discovery atomic.Int32
}

// New returns a Server. Call Run once.
func New(cfg Config) *Server {
	cfg = cfg.withDefaults()
	cfg.Key = append([]byte(nil), cfg.Key...)
	return &Server{cfg: cfg, cmds: newCommandGate(cfg.CommandCooldown), conns: make(map[net.Conn]struct{}), ready: make(chan struct{})}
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

// hasKey reports whether encrypted clients can be served.
func (s *Server) hasKey() bool { return s.cfg.KeySource != nil || len(s.cfg.Key) != 0 }

func allZero(b []byte) bool {
	var v byte
	for _, c := range b {
		v |= c
	}
	return v == 0
}

// handshakeKey returns the key for one handshake. The caller owns the slice and wipes
// it. A source that fails, or gives a key that is not 32 bytes or is all zero, is
// errNoKey; the error never carries the key.
func (s *Server) handshakeKey() ([]byte, error) {
	var key []byte
	if s.cfg.KeySource != nil {
		k, err := s.cfg.KeySource()
		if err != nil {
			return nil, errNoKey
		}
		key = k
	} else {
		key = append([]byte(nil), s.cfg.Key...)
	}
	if len(key) != noise.KeySize || allZero(key) {
		clear(key)
		return nil, errNoKey
	}
	return key, nil
}

// Run listens and serves until ctx is cancelled, then closes the listener and every
// connection and waits for them. A busy port is retried every RetryInterval. Run
// returns nil after a normal stop.
func (s *Server) Run(ctx context.Context) error {
	if len(s.cfg.Key) != 0 && len(s.cfg.Key) != noise.KeySize {
		return noise.ErrBadKey
	}
	if !s.hasKey() && !s.cfg.AllowPlaintext {
		return ErrEncryptionRequired
	}
	if err := s.cfg.Identity.validate(); err != nil {
		return err
	}
	s.ctx = ctx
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
	// The announcement starts only once the port is open, and ends with ctx, so the
	// device is never announced while it cannot be reached.
	if s.cfg.Advertise != nil {
		d := discoveryFor(s.cfg.Identity, ln.Addr(), s.hasKey())
		wg.Add(1)
		go func() {
			defer wg.Done()
			s.advertiseLoop(ctx, d)
		}()
	}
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

func (s *Server) deviceInfo() *proto.DeviceInfoResponse {
	return &proto.DeviceInfoResponse{
		Name:                   s.cfg.Identity.Name,
		MACAddress:             s.cfg.Identity.MAC,
		ESPHomeVersion:         ESPHomeVersion,
		Model:                  "SimpleNVR",
		Manufacturer:           "SimpleNVR",
		FriendlyName:           "SimpleNVR",
		APIEncryptionSupported: s.hasKey(),
	}
}
