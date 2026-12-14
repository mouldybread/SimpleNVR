package esphome

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"testing"
	"time"

	"simplenvr/internal/esphome/noise"
	"simplenvr/internal/esphome/proto"
)

func testKey(b byte) []byte { return bytes.Repeat([]byte{b}, noise.KeySize) }

func encryptedServer(fb *fakeBackend, key []byte, plaintext bool) func(*Config) {
	return func(c *Config) {
		c.Key = key
		c.AllowPlaintext = plaintext
		if fb != nil {
			c.Backend = fb
		}
		c.PollInterval = 20 * time.Millisecond
		c.CommandCooldown = 100 * time.Millisecond
	}
}

// noiseClient is a client of the encrypted protocol built on the Initiator.
type noiseClient struct {
	cl         *testClient
	send, recv *noise.Cipher
	serverName string
	serverMAC  string
}

// handshake does the client side of the handshake. When the server refuses it, the
// payload of the refusal is returned and the client is nil.
func (ts *testServer) handshake(t *testing.T, key []byte) (*noiseClient, []byte) {
	t.Helper()
	cl := ts.dial(t)
	ini, err := noise.NewInitiator(key)
	if err != nil {
		t.Fatal(err)
	}
	m1, err := ini.WriteMessage1()
	if err != nil {
		t.Fatal(err)
	}
	cl.writeRaw(t, append(noiseFrame(nil), noiseFrame(append([]byte{0x00}, m1...))...))
	_ = cl.c.SetReadDeadline(time.Now().Add(3 * time.Second))
	hello, err := readNoiseFrame(cl.br, maxNoiseFrame)
	if err != nil {
		t.Fatalf("server hello: %v", err)
	}
	parts := bytes.Split(hello[1:], []byte{0})
	if hello[0] != 0x01 || len(parts) != 3 || len(parts[2]) != 0 {
		t.Fatalf("server hello = %q", hello)
	}
	frame, err := readNoiseFrame(cl.br, maxNoiseFrame)
	if err != nil {
		t.Fatalf("handshake answer: %v", err)
	}
	if len(frame) == 0 {
		t.Fatal("empty handshake answer")
	}
	if frame[0] != 0x00 {
		return nil, frame
	}
	if err := ini.ReadMessage2(frame[1:]); err != nil {
		t.Fatalf("ReadMessage2: %v", err)
	}
	send, recv, err := ini.Split()
	if err != nil {
		t.Fatal(err)
	}
	return &noiseClient{cl: cl, send: send, recv: recv, serverName: string(parts[0]), serverMAC: string(parts[1])}, nil
}

func (ts *testServer) handshakeOK(t *testing.T, key []byte) *noiseClient {
	t.Helper()
	nc, refusal := ts.handshake(t, key)
	if nc == nil {
		t.Fatalf("the server refused the handshake: %q", refusal)
	}
	return nc
}

func (nc *noiseClient) frame(t *testing.T, typ uint32, payload []byte) []byte {
	t.Helper()
	pt := append([]byte{byte(typ >> 8), byte(typ), byte(len(payload) >> 8), byte(len(payload))}, payload...)
	ct, err := nc.send.Encrypt(pt)
	if err != nil {
		t.Fatal(err)
	}
	return noiseFrame(ct)
}

func (nc *noiseClient) sendMsg(t *testing.T, m proto.Message) {
	t.Helper()
	body, err := m.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	nc.cl.writeRaw(t, nc.frame(t, m.ID(), body))
}

func (nc *noiseClient) recvMsg(t *testing.T) proto.Message {
	t.Helper()
	_ = nc.cl.c.SetReadDeadline(time.Now().Add(3 * time.Second))
	ct, err := readNoiseFrame(nc.cl.br, maxNoiseFrame)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	pt, err := nc.recv.Decrypt(ct)
	if err != nil || len(pt) < 4 {
		t.Fatalf("decrypt: %v (%d bytes)", err, len(pt))
	}
	typ := uint32(pt[0])<<8 | uint32(pt[1])
	m := proto.New(typ)
	if m == nil {
		t.Fatalf("unknown message type %d", typ)
	}
	if err := m.Unmarshal(pt[4:]); err != nil {
		t.Fatalf("message %d: %v", typ, err)
	}
	return m
}

func noiseWaitFor[T proto.Message](t *testing.T, nc *noiseClient) T {
	t.Helper()
	for i := 0; i < 50; i++ {
		if m, ok := nc.recvMsg(t).(T); ok {
			return m
		}
	}
	var zero T
	t.Fatalf("no %T received", zero)
	return zero
}

// expectClosed reads until the connection ends; frames that are still on their way
// are skipped.
func expectClosedRaw(t *testing.T, cl *testClient) {
	t.Helper()
	for i := 0; i < 100; i++ {
		_ = cl.c.SetReadDeadline(time.Now().Add(3 * time.Second))
		if _, err := readNoiseFrame(cl.br, maxNoiseFrame); err != nil {
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() {
				t.Fatal("connection is still open")
			}
			return
		}
	}
	t.Fatal("connection kept sending frames")
}

func TestEncryptedSession(t *testing.T) {
	key, fb := testKey(7), newFakeBackend()
	ts := startTestServer(t, encryptedServer(fb, key, false))
	nc := ts.handshakeOK(t, key)
	if nc.serverName != ts.id.Name || nc.serverMAC != ts.id.MAC {
		t.Fatalf("server hello named %q %q, want %q %q", nc.serverName, nc.serverMAC, ts.id.Name, ts.id.MAC)
	}

	nc.sendMsg(t, &proto.HelloRequest{ClientInfo: "test", APIVersionMajor: 1, APIVersionMinor: 10})
	if hello, ok := nc.recvMsg(t).(*proto.HelloResponse); !ok || hello.Name != ts.id.Name || hello.APIVersionMinor != 19 {
		t.Fatalf("hello = %+v", hello)
	}
	nc.sendMsg(t, &proto.DeviceInfoRequest{})
	if info, ok := nc.recvMsg(t).(*proto.DeviceInfoResponse); !ok || !info.APIEncryptionSupported {
		t.Fatalf("device info = %+v", info)
	}

	nc.sendMsg(t, &proto.ListEntitiesRequest{})
	for i := 0; i < 4; i++ {
		nc.recvMsg(t)
	}
	if _, ok := nc.recvMsg(t).(*proto.ListEntitiesDoneResponse); !ok {
		t.Fatal("expected ListEntitiesDoneResponse")
	}
	nc.sendMsg(t, &proto.SubscribeStatesRequest{})
	for i := 0; i < 4; i++ {
		nc.recvMsg(t)
	}

	key1 := Key("camera_id_a_recording")
	nc.sendMsg(t, &proto.SwitchCommandRequest{Key: key1, State: true})
	if m := noiseWaitFor[*proto.SwitchStateResponse](t, nc); !m.State {
		t.Fatalf("switch state = %+v", m)
	}
	fb.set("disk_used", State{Known: true, Number: 50})
	if m := noiseWaitFor[*proto.SensorStateResponse](t, nc); m.State != 50 {
		t.Fatalf("pushed sensor state = %+v", m)
	}
	nc.sendMsg(t, &proto.PingRequest{})
	noiseWaitFor[*proto.PingResponse](t, nc)
	nc.sendMsg(t, &proto.DisconnectRequest{})
	noiseWaitFor[*proto.DisconnectResponse](t, nc)
	expectClosedRaw(t, nc.cl)
}

func TestWrongKeyIsRefusedWithTheDevicesWords(t *testing.T) {
	ts := startTestServer(t, encryptedServer(nil, testKey(7), false))
	nc, refusal := ts.handshake(t, testKey(8))
	if nc != nil {
		t.Fatal("a client with the wrong key got in")
	}
	if want := append([]byte{0x01}, handshakeMACFailure...); !bytes.Equal(refusal, want) {
		t.Fatalf("refusal = %q, want %q", refusal, want)
	}
}

func TestPlaintextClientIsRefusedWhenAKeyIsSet(t *testing.T) {
	ts := startTestServer(t, encryptedServer(nil, testKey(7), false))
	cl := ts.dial(t)
	cl.send(t, &proto.HelloRequest{ClientInfo: "plain", APIVersionMajor: 1, APIVersionMinor: 10})
	_ = cl.c.SetReadDeadline(time.Now().Add(3 * time.Second))
	var got [3]byte
	if _, err := io.ReadFull(cl.br, got[:]); err != nil || got != [3]byte{0x01, 0x00, 0x00} {
		t.Fatalf("answer to a plaintext client = %x, %v", got, err)
	}
	expectClosedRaw(t, cl)
}

func TestEncryptedClientIsRefusedWithoutAKey(t *testing.T) {
	ts := startTestServer(t, nil)
	cl := ts.dial(t)
	cl.writeRaw(t, noiseFrame(nil))
	expectClosedRaw(t, cl)
}

func TestBothKindsOfClientCanShareThePort(t *testing.T) {
	key := testKey(7)
	ts := startTestServer(t, encryptedServer(nil, key, true))

	plain := ts.dial(t)
	if hello := plain.hello(t); hello.Name != ts.id.Name {
		t.Fatalf("plaintext hello = %+v", hello)
	}
	nc := ts.handshakeOK(t, key)
	nc.sendMsg(t, &proto.HelloRequest{ClientInfo: "enc", APIVersionMajor: 1, APIVersionMinor: 10})
	if hello, ok := nc.recvMsg(t).(*proto.HelloResponse); !ok || hello.Name != ts.id.Name {
		t.Fatalf("encrypted hello = %+v", hello)
	}
}

func TestBadEncryptedFramesCloseTheConnection(t *testing.T) {
	key := testKey(7)
	ts := startTestServer(t, encryptedServer(nil, key, false))

	ready := func(t *testing.T) *noiseClient {
		nc := ts.handshakeOK(t, key)
		nc.sendMsg(t, &proto.HelloRequest{ClientInfo: "test", APIVersionMajor: 1, APIVersionMinor: 10})
		nc.recvMsg(t)
		return nc
	}
	t.Run("tampered", func(t *testing.T) {
		nc := ready(t)
		f := nc.frame(t, proto.IDPingRequest, nil)
		f[len(f)-1] ^= 1
		nc.cl.writeRaw(t, f)
		expectClosedRaw(t, nc.cl)
	})
	t.Run("replayed", func(t *testing.T) {
		nc := ready(t)
		f := nc.frame(t, proto.IDPingRequest, nil)
		nc.cl.writeRaw(t, f)
		noiseWaitFor[*proto.PingResponse](t, nc)
		nc.cl.writeRaw(t, f)
		expectClosedRaw(t, nc.cl)
	})
	t.Run("plaintext frame after the handshake", func(t *testing.T) {
		nc := ready(t)
		nc.cl.writeRaw(t, []byte{0x00, 0x00, 0x00})
		expectClosedRaw(t, nc.cl)
	})
	t.Run("too short inside", func(t *testing.T) {
		nc := ready(t)
		ct, err := nc.send.Encrypt([]byte{0, 7, 0})
		if err != nil {
			t.Fatal(err)
		}
		nc.cl.writeRaw(t, noiseFrame(ct))
		expectClosedRaw(t, nc.cl)
	})
	t.Run("length field does not match", func(t *testing.T) {
		nc := ready(t)
		ct, err := nc.send.Encrypt([]byte{0, 7, 0, 5})
		if err != nil {
			t.Fatal(err)
		}
		nc.cl.writeRaw(t, noiseFrame(ct))
		expectClosedRaw(t, nc.cl)
	})
	t.Run("garbage as the handshake", func(t *testing.T) {
		cl := ts.dial(t)
		cl.writeRaw(t, append(noiseFrame(nil), noiseFrame(bytes.Repeat([]byte{0}, 49))...))
		expectClosedRaw(t, cl)
	})
	t.Run("wrong size handshake", func(t *testing.T) {
		cl := ts.dial(t)
		cl.writeRaw(t, append(noiseFrame(nil), noiseFrame(bytes.Repeat([]byte{0}, 20))...))
		expectClosedRaw(t, cl)
	})
}

func TestHandshakeThatNeverFinishesIsClosed(t *testing.T) {
	ts := startTestServer(t, func(c *Config) {
		c.Key = testKey(7)
		c.AllowPlaintext = false
		c.HelloTimeout = 150 * time.Millisecond
	})
	cl := ts.dial(t)
	cl.writeRaw(t, noiseFrame(nil))
	expectClosedRaw(t, cl)
}

func TestKeyMustBe32Bytes(t *testing.T) {
	id, err := NewIdentity()
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range []int{1, 16, 31, 33} {
		err := New(Config{Identity: id, Addr: "127.0.0.1:0", Key: make([]byte, n)}).Run(context.Background())
		if !errors.Is(err, noise.ErrBadKey) {
			t.Errorf("%d-byte key: got %v", n, err)
		}
	}
}

func TestNoiseTransportRefusesWhatDoesNotFit(t *testing.T) {
	psk := testKey(7)
	ini, _ := noise.NewInitiator(psk)
	resp, _ := noise.NewResponder(psk)
	m1, _ := ini.WriteMessage1()
	if err := resp.ReadMessage1(m1); err != nil {
		t.Fatal(err)
	}
	m2, _ := resp.WriteMessage2()
	if err := ini.ReadMessage2(m2); err != nil {
		t.Fatal(err)
	}
	recv, send, err := resp.Split()
	if err != nil {
		t.Fatal(err)
	}
	tr := &noiseTransport{recv: recv, send: send}
	if _, err := tr.appendFrame(nil, 1, make([]byte, noiseMaxPayload+1)); !errors.Is(err, proto.ErrFrameTooLarge) {
		t.Errorf("oversized payload: got %v", err)
	}
	if _, err := tr.appendFrame(nil, proto.MaxMessageType+1, nil); !errors.Is(err, proto.ErrBadType) {
		t.Errorf("bad type: got %v", err)
	}
	f, err := tr.appendFrame(nil, 1, make([]byte, noiseMaxPayload))
	if err != nil || len(f) != 3+maxNoiseFrame {
		t.Errorf("largest payload: %d bytes, %v", len(f), err)
	}
}
