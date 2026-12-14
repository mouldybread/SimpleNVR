package esphome

import (
	"testing"
	"time"

	"simplenvr/internal/esphome/proto"
)

func eventuallyTrue(t *testing.T, what string, f func() bool) {
	t.Helper()
	end := time.Now().Add(3 * time.Second)
	for time.Now().Before(end) {
		if f() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestDisconnectClientsClosesEveryConnectionAndTheServerKeepsRunning(t *testing.T) {
	key := testKey(7)
	ts := startTestServer(t, func(c *Config) {
		encryptedServer(nil, key, false)(c)
		c.MaxClients = 4
	})
	nc := ts.handshakeOK(t, key)
	nc.sendMsg(t, &proto.HelloRequest{ClientInfo: "test", APIVersionMajor: 1, APIVersionMinor: 10})
	nc.recvMsg(t)

	// A client that has only sent its hello is still in the handshake.
	half := ts.dial(t)
	half.writeRaw(t, noiseFrame(nil))

	eventuallyTrue(t, "both connections to be tracked", func() bool { return ts.Connections() == 2 })
	if !ts.Listening() {
		t.Fatal("the server is not listening")
	}
	if n := ts.DisconnectClients(); n != 2 {
		t.Fatalf("DisconnectClients = %d, want 2", n)
	}
	expectClosedRaw(t, nc.cl)
	expectClosedRaw(t, half)

	again := ts.handshakeOK(t, key)
	again.sendMsg(t, &proto.HelloRequest{ClientInfo: "again", APIVersionMajor: 1, APIVersionMinor: 10})
	if _, ok := again.recvMsg(t).(*proto.HelloResponse); !ok {
		t.Fatal("a client that came back was not served")
	}
}
