package esphome

import (
	"bytes"
	"context"
	"errors"
	"net"
	"sync"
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

// handshakeFull does the client side of the handshake. sendHello is the hello frame it
// sends; prologueHello is the hello its prologue is made from (the two are equal for
// a correct client). When the server refuses the handshake, the payload of the refusal
// is returned and the client is nil.
func (ts *testServer) handshakeFull(t *testing.T, key, sendHello, prologueHello []byte) (*noiseClient, []byte) {
	t.Helper()
	cl := ts.dial(t)
	ini, err := noise.NewInitiatorForHello(key, prologueHello)
	if err != nil {
		t.Fatal(err)
	}
	m1, err := ini.WriteMessage1()
	if err != nil {
		t.Fatal(err)
	}
	cl.writeRaw(t, append(noiseFrame(sendHello), noiseFrame(append([]byte{0x00}, m1...))...))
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

func (ts *testServer) handshake(t *testing.T, key []byte) (*noiseClient, []byte) {
	t.Helper()
	return ts.handshakeFull(t, key, nil, nil)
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

// expectClosedRaw reads until the connection ends; frames that are still on their way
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

// readReject reads the reject frame the server sends and returns its text. When
// afterHello is true the server hello comes first and is skipped.
func readReject(t *testing.T, cl *testClient, afterHello bool) string {
	t.Helper()
	_ = cl.c.SetReadDeadline(time.Now().Add(3 * time.Second))
	if afterHello {
		if _, err := readNoiseFrame(cl.br, maxNoiseFrame); err != nil {
			t.Fatalf("server hello: %v", err)
		}
	}
	f, err := readNoiseFrame(cl.br, maxNoiseFrame)
	if err != nil || len(f) == 0 || f[0] != 0x01 {
		t.Fatalf("reject frame = %q, %v", f, err)
	}
	return string(f[1:])
}

func TestEncryptedSession(t *testing.T) {
	key, fb := testKey(7), newFakeBackend()
	ts := startTestServer(t, encryptedServer(fb, key, false))
	nc := ts.handshakeOK(t, key)
	if nc.serverName != ts.id.Name || nc.serverMAC != hexMAC(ts.id.MAC) {
		t.Fatalf("server hello named %q %q, want %q %q", nc.serverName, nc.serverMAC, ts.id.Name, hexMAC(ts.id.MAC))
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

func TestRejectTexts(t *testing.T) {
	ts := startTestServer(t, encryptedServer(nil, testKey(7), false))
	plain, err := proto.AppendFrame(nil, proto.IDHelloRequest, nil)
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name       string
		send       []byte
		afterHello bool
		want       string
	}{
		{"plaintext client", plain, false, rejectBadIndicator},
		{"http request", []byte("GET / HTTP/1.1\r\n\r\n"), false, rejectBadIndicator},
		{"hello too long", noiseFrame(make([]byte, maxHandshakeFrame+1)), false, rejectBadLen},
		{"handshake too long", append(noiseFrame(nil), noiseFrame(make([]byte, maxHandshakeFrame+1))...), true, rejectBadLen},
		{"empty handshake", append(noiseFrame(nil), noiseFrame(nil)...), true, rejectEmpty},
		{"bad status byte", append(noiseFrame(nil), noiseFrame(append([]byte{0x01}, make([]byte, 48)...))...), true, rejectBadStatus},
		{"wrong size handshake", append(noiseFrame(nil), noiseFrame(make([]byte, 20))...), true, rejectHandshake},
		{"bad indicator in handshake", append(noiseFrame(nil), 0x00, 0x00, 0x01), true, rejectBadIndicator},
		{"garbage handshake", append(noiseFrame(nil), noiseFrame(make([]byte, 49))...), true, handshakeMACFailure},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			cl := ts.dial(t)
			cl.writeRaw(t, c.send)
			if got := readReject(t, cl, c.afterHello); got != c.want {
				t.Fatalf("reject text = %q, want %q", got, c.want)
			}
			expectClosedRaw(t, cl)
		})
	}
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

func TestThePrologueFollowsTheClientsHello(t *testing.T) {
	key := testKey(7)
	ts := startTestServer(t, encryptedServer(nil, key, false))
	hello := []byte("abc")

	nc, refusal := ts.handshakeFull(t, key, hello, hello)
	if nc == nil {
		t.Fatalf("a client with a hello and the matching prologue was refused: %q", refusal)
	}
	nc.sendMsg(t, &proto.HelloRequest{ClientInfo: "abc", APIVersionMajor: 1, APIVersionMinor: 10})
	if _, ok := nc.recvMsg(t).(*proto.HelloResponse); !ok {
		t.Fatal("expected a HelloResponse")
	}

	nc, refusal = ts.handshakeFull(t, key, hello, nil)
	if nc != nil || string(refusal) != "\x01"+handshakeMACFailure {
		t.Fatalf("a client whose prologue ignores its hello: refusal %q", refusal)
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
	t.Run("bytes after the payload", func(t *testing.T) {
		nc := ready(t)
		ct, err := nc.send.Encrypt([]byte{byte(proto.IDPingRequest >> 8), byte(proto.IDPingRequest), 0, 0, 0xAA})
		if err != nil {
			t.Fatal(err)
		}
		nc.cl.writeRaw(t, noiseFrame(ct))
		expectClosedRaw(t, nc.cl)
	})
	t.Run("larger than the read limit", func(t *testing.T) {
		nc := ready(t)
		nc.cl.writeRaw(t, noiseFrame(make([]byte, maxNoiseRead+1)))
		expectClosedRaw(t, nc.cl)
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

func TestKeyIsAskedForAtEveryHandshake(t *testing.T) {
	var mu sync.Mutex
	current := testKey(7)
	source := func() ([]byte, error) {
		mu.Lock()
		defer mu.Unlock()
		return append([]byte(nil), current...), nil
	}
	ts := startTestServer(t, func(c *Config) {
		c.KeySource = source
		c.AllowPlaintext = false
		// One connection stays open and the refused one may still hold its slot when the
		// next client dials, so two slots are not enough.
		c.MaxClients = 4
	})
	nc := ts.handshakeOK(t, testKey(7))
	nc.sendMsg(t, &proto.HelloRequest{ClientInfo: "test", APIVersionMajor: 1, APIVersionMinor: 10})
	nc.recvMsg(t)
	nc.sendMsg(t, &proto.DeviceInfoRequest{})
	if info, ok := nc.recvMsg(t).(*proto.DeviceInfoResponse); !ok || !info.APIEncryptionSupported {
		t.Fatalf("device info = %+v", info)
	}

	mu.Lock()
	current = testKey(9)
	mu.Unlock()
	if nc, refusal := ts.handshake(t, testKey(7)); nc != nil || string(refusal) != "\x01"+handshakeMACFailure {
		t.Fatalf("the old key after a replacement: refusal %q", refusal)
	}
	ts.handshakeOK(t, testKey(9))
}

func TestNoUsableKeyClosesWithoutAnAnswer(t *testing.T) {
	sources := map[string]func() ([]byte, error){
		"error":      func() ([]byte, error) { return nil, errors.New("no key") },
		"short key":  func() ([]byte, error) { return make([]byte, 16), nil },
		"all zero":   func() ([]byte, error) { return make([]byte, noise.KeySize), nil },
		"empty key":  func() ([]byte, error) { return nil, nil },
		"long key":   func() ([]byte, error) { return testKey(7)[:0:0], nil },
		"33 bytes":   func() ([]byte, error) { return append(testKey(7), 1), nil },
	}
	for name, src := range sources {
		t.Run(name, func(t *testing.T) {
			ts := startTestServer(t, func(c *Config) {
				c.KeySource = src
				c.AllowPlaintext = false
			})
			cl := ts.dial(t)
			cl.writeRaw(t, noiseFrame(nil))
			expectClosedRaw(t, cl)
		})
	}
}

func TestHandshakeKeyIsACopy(t *testing.T) {
	s := New(Config{Key: testKey(7)})
	k, err := s.handshakeKey()
	if err != nil {
		t.Fatal(err)
	}
	clear(k)
	k2, err := s.handshakeKey()
	if err != nil || !bytes.Equal(k2, testKey(7)) {
		t.Fatalf("wiping a handed-out key changed the server's key: %x, %v", k2, err)
	}
}

func TestHexMAC(t *testing.T) {
	if got := hexMAC("0A:1B:2C:3D:4E:5F"); got != "0a1b2c3d4e5f" {
		t.Fatalf("hexMAC = %q", got)
	}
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
