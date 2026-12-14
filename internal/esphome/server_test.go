package esphome

import (
	"bufio"
	"context"
	"errors"
	"net"
	"testing"
	"time"

	"simplenvr/internal/esphome/proto"
)

type testServer struct {
	*Server
	cancel context.CancelFunc
	done   chan struct{}
	err    error
	id     Identity
}

func startTestServer(t *testing.T, edit func(*Config)) *testServer {
	t.Helper()
	id, err := NewIdentity()
	if err != nil {
		t.Fatal(err)
	}
	cfg := Config{
		Addr:           "127.0.0.1:0",
		Identity:       id,
		AllowPlaintext: true,
		MaxClients:     2,
		HelloTimeout:   2 * time.Second,
		IdleTimeout:    5 * time.Second,
		WriteTimeout:   time.Second,
		RetryInterval:  20 * time.Millisecond,
		Logf:           t.Logf,
	}
	if edit != nil {
		edit(&cfg)
	}
	ctx, cancel := context.WithCancel(context.Background())
	ts := &testServer{Server: New(cfg), cancel: cancel, done: make(chan struct{}), id: cfg.Identity}
	go func() {
		ts.err = ts.Server.Run(ctx)
		close(ts.done)
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case <-ts.done:
		case <-time.After(5 * time.Second):
			t.Error("server did not stop")
		}
	})
	return ts
}

func (ts *testServer) waitReady(t *testing.T) {
	t.Helper()
	select {
	case <-ts.Ready():
	case <-ts.done:
		t.Fatalf("server stopped early: %v", ts.err)
	case <-time.After(5 * time.Second):
		t.Fatal("server not ready")
	}
}

type testClient struct {
	c  net.Conn
	br *bufio.Reader
}

func (ts *testServer) dial(t *testing.T) *testClient {
	t.Helper()
	ts.waitReady(t)
	c, err := net.Dial("tcp", ts.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return &testClient{c: c, br: bufio.NewReader(c)}
}

func (cl *testClient) writeRaw(t *testing.T, b []byte) {
	t.Helper()
	_ = cl.c.SetWriteDeadline(time.Now().Add(3 * time.Second))
	if _, err := cl.c.Write(b); err != nil {
		t.Fatal(err)
	}
}

func (cl *testClient) send(t *testing.T, m proto.Message) {
	t.Helper()
	body, err := m.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	frame, err := proto.AppendFrame(nil, m.ID(), body)
	if err != nil {
		t.Fatal(err)
	}
	cl.writeRaw(t, frame)
}

func (cl *testClient) recv(t *testing.T) proto.Message {
	t.Helper()
	_ = cl.c.SetReadDeadline(time.Now().Add(3 * time.Second))
	typ, payload, err := proto.ReadFrame(cl.br)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	m := proto.New(typ)
	if m == nil {
		t.Fatalf("unknown message type %d", typ)
	}
	if err := m.Unmarshal(payload); err != nil {
		t.Fatalf("message %d: %v", typ, err)
	}
	return m
}

func (cl *testClient) expectClosed(t *testing.T) {
	t.Helper()
	_ = cl.c.SetReadDeadline(time.Now().Add(3 * time.Second))
	_, _, err := proto.ReadFrame(cl.br)
	if err == nil {
		t.Fatal("expected the connection to be closed, got a frame")
	}
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		t.Fatal("connection is still open")
	}
}

func (cl *testClient) hello(t *testing.T) *proto.HelloResponse {
	t.Helper()
	cl.send(t, &proto.HelloRequest{ClientInfo: "test", APIVersionMajor: 1, APIVersionMinor: 10})
	resp, ok := cl.recv(t).(*proto.HelloResponse)
	if !ok {
		t.Fatal("expected a HelloResponse")
	}
	return resp
}

func TestHandshakeAndBasicRequests(t *testing.T) {
	ts := startTestServer(t, nil)
	cl := ts.dial(t)
	hello := cl.hello(t)
	if hello.APIVersionMajor != 1 || hello.APIVersionMinor != 19 || hello.Name != ts.id.Name || hello.ServerInfo == "" {
		t.Fatalf("hello = %+v", hello)
	}

	cl.send(t, &proto.DeviceInfoRequest{})
	info, ok := cl.recv(t).(*proto.DeviceInfoResponse)
	if !ok {
		t.Fatal("expected a DeviceInfoResponse")
	}
	if info.Name != ts.id.Name || info.MACAddress != ts.id.MAC || info.ESPHomeVersion != ESPHomeVersion || info.APIEncryptionSupported {
		t.Fatalf("device info = %+v", info)
	}

	cl.send(t, &proto.PingRequest{})
	if _, ok := cl.recv(t).(*proto.PingResponse); !ok {
		t.Fatal("expected a PingResponse")
	}
	cl.send(t, &proto.ListEntitiesRequest{})
	if _, ok := cl.recv(t).(*proto.ListEntitiesDoneResponse); !ok {
		t.Fatal("expected a ListEntitiesDoneResponse")
	}
	cl.send(t, &proto.SubscribeStatesRequest{})
	cl.send(t, &proto.DeviceCapabilitiesRequest{})
	if _, ok := cl.recv(t).(*proto.DeviceCapabilitiesResponse); !ok {
		t.Fatal("expected a DeviceCapabilitiesResponse")
	}
	cl.send(t, &proto.DisconnectRequest{})
	if _, ok := cl.recv(t).(*proto.DisconnectResponse); !ok {
		t.Fatal("expected a DisconnectResponse")
	}
	cl.expectClosed(t)
}

func TestFirstMessageMustBeHello(t *testing.T) {
	ts := startTestServer(t, nil)
	cl := ts.dial(t)
	cl.send(t, &proto.PingRequest{})
	cl.expectClosed(t)

	unknown, err := proto.AppendFrame(nil, 9999, []byte{1, 2, 3})
	if err != nil {
		t.Fatal(err)
	}
	cl2 := ts.dial(t)
	cl2.writeRaw(t, unknown)
	cl2.expectClosed(t)
}

func TestEncryptedIndicatorAndOversizedFramesAreRefused(t *testing.T) {
	ts := startTestServer(t, nil)
	cl := ts.dial(t)
	cl.writeRaw(t, []byte{0x01, 0x00, 0x00})
	cl.expectClosed(t)

	big := append([]byte{0x00}, proto.AppendVarint(nil, proto.MaxPayload+1)...)
	big = append(big, 0x01)
	cl2 := ts.dial(t)
	cl2.writeRaw(t, big)
	cl2.expectClosed(t)
}

func TestMalformedHelloClosesTheConnection(t *testing.T) {
	ts := startTestServer(t, nil)
	cl := ts.dial(t)
	frame, err := proto.AppendFrame(nil, proto.IDHelloRequest, []byte{0x0a, 0x05, 'a'})
	if err != nil {
		t.Fatal(err)
	}
	cl.writeRaw(t, frame)
	cl.expectClosed(t)
}

func TestUnknownMessagesAfterHelloAreIgnored(t *testing.T) {
	ts := startTestServer(t, nil)
	cl := ts.dial(t)
	cl.hello(t)
	unknown, err := proto.AppendFrame(nil, 9999, []byte{1, 2, 3})
	if err != nil {
		t.Fatal(err)
	}
	cl.writeRaw(t, unknown)
	cl.send(t, &proto.PingRequest{})
	if _, ok := cl.recv(t).(*proto.PingResponse); !ok {
		t.Fatal("expected a PingResponse after an unknown message")
	}
}

func TestSilentClientIsClosedAfterHelloTimeout(t *testing.T) {
	ts := startTestServer(t, func(c *Config) { c.HelloTimeout = 100 * time.Millisecond })
	cl := ts.dial(t)
	cl.expectClosed(t)
}

func TestIdleClientIsClosedAfterHello(t *testing.T) {
	ts := startTestServer(t, func(c *Config) { c.IdleTimeout = 150 * time.Millisecond })
	cl := ts.dial(t)
	cl.hello(t)
	cl.expectClosed(t)
}

func TestClientLimit(t *testing.T) {
	ts := startTestServer(t, func(c *Config) { c.MaxClients = 1 })
	first := ts.dial(t)
	first.hello(t)
	second := ts.dial(t)
	second.expectClosed(t)

	first.c.Close()
	deadline := time.Now().Add(3 * time.Second)
	for {
		cl := ts.dial(t)
		cl.send(t, &proto.HelloRequest{ClientInfo: "again", APIVersionMajor: 1, APIVersionMinor: 10})
		_ = cl.c.SetReadDeadline(time.Now().Add(500 * time.Millisecond))
		if typ, _, err := proto.ReadFrame(cl.br); err == nil && typ == proto.IDHelloResponse {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the slot was not released after the first client left")
		}
	}
}

func TestShutdownClosesClientsAndReturns(t *testing.T) {
	ts := startTestServer(t, nil)
	cl := ts.dial(t)
	cl.hello(t)
	ts.cancel()
	select {
	case <-ts.done:
	case <-time.After(3 * time.Second):
		t.Fatal("Run did not return after cancel")
	}
	if ts.err != nil {
		t.Fatalf("Run returned %v", ts.err)
	}
	cl.expectClosed(t)
}

func TestBusyPortIsRetried(t *testing.T) {
	blocker, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer blocker.Close()
	addr := blocker.Addr().String()
	ts := startTestServer(t, func(c *Config) { c.Addr = addr })
	select {
	case <-ts.Ready():
		t.Fatal("server claims to listen on a busy port")
	case <-time.After(150 * time.Millisecond):
	}
	blocker.Close()
	ts.waitReady(t)
	cl := ts.dial(t)
	cl.hello(t)
}

func TestCancelWhileThePortIsBusyStops(t *testing.T) {
	blocker, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer blocker.Close()
	ts := startTestServer(t, func(c *Config) { c.Addr = blocker.Addr().String() })
	time.Sleep(100 * time.Millisecond)
	ts.cancel()
	select {
	case <-ts.done:
	case <-time.After(3 * time.Second):
		t.Fatal("Run did not stop while retrying")
	}
	if ts.err != nil {
		t.Fatalf("Run returned %v", ts.err)
	}
}

func TestPlaintextIsRefusedByDefault(t *testing.T) {
	id, err := NewIdentity()
	if err != nil {
		t.Fatal(err)
	}
	err = New(Config{Identity: id, Addr: "127.0.0.1:0"}).Run(context.Background())
	if !errors.Is(err, ErrEncryptionRequired) {
		t.Fatalf("got %v, want ErrEncryptionRequired", err)
	}
}

func TestInvalidIdentityIsRefused(t *testing.T) {
	err := New(Config{AllowPlaintext: true, Addr: "127.0.0.1:0", Identity: Identity{Name: "Bad Name", MAC: "nope"}}).Run(context.Background())
	if err == nil {
		t.Fatal("invalid identity accepted")
	}
}
