package noise

import (
	"bytes"
	"encoding/hex"
	"errors"
	"testing"
)

const vecInitiatorSeed = "404142434445464748494a4b4c4d4e4f505152535455565758595a5b5c5d5e5f"

func TestInitiatorKnownAnswers(t *testing.T) {
	ini, err := newInitiator(unhex(t, vecPSK), []byte(Prologue), fixedEphemeral(t, vecInitiatorSeed))
	if err != nil {
		t.Fatal(err)
	}
	m1, err := ini.WriteMessage1()
	if err != nil || hex.EncodeToString(m1) != vecMsg1 {
		t.Fatalf("message 1 = %x, %v; want %s", m1, err, vecMsg1)
	}
	if err := ini.ReadMessage2(unhex(t, vecMsg2)); err != nil {
		t.Fatalf("ReadMessage2: %v", err)
	}
	send, recv, err := ini.Split()
	if err != nil {
		t.Fatal(err)
	}
	for i, c := range []struct{ plain, want string }{{"hello from the client", vecI2R0}, {"second", vecI2R1}} {
		got, err := send.Encrypt([]byte(c.plain))
		if err != nil || hex.EncodeToString(got) != c.want {
			t.Fatalf("client message %d = %x, %v; want %s", i, got, err, c.want)
		}
	}
	for i, c := range []struct{ ct, want string }{{vecR2I0, "hello from the server"}, {vecR2I1, ""}} {
		got, err := recv.Decrypt(unhex(t, c.ct))
		if err != nil || string(got) != c.want {
			t.Fatalf("server message %d: %q, %v; want %q", i, got, err, c.want)
		}
	}
}

func TestInitiatorAndResponderAgree(t *testing.T) {
	psk := unhex(t, vecPSK)
	ini, err := NewInitiator(psk)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := NewResponder(psk)
	if err != nil {
		t.Fatal(err)
	}
	m1, err := ini.WriteMessage1()
	if err != nil || len(m1) != Message1Size {
		t.Fatalf("message 1: %d bytes, %v", len(m1), err)
	}
	if err := resp.ReadMessage1(m1); err != nil {
		t.Fatal(err)
	}
	m2, err := resp.WriteMessage2()
	if err != nil {
		t.Fatal(err)
	}
	if err := ini.ReadMessage2(m2); err != nil {
		t.Fatal(err)
	}
	cSend, cRecv, err := ini.Split()
	if err != nil {
		t.Fatal(err)
	}
	sRecv, sSend, err := resp.Split()
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		ct, _ := cSend.Encrypt([]byte("to the server"))
		if got, err := sRecv.Decrypt(ct); err != nil || !bytes.Equal(got, []byte("to the server")) {
			t.Fatalf("client to server, message %d: %q, %v", i, got, err)
		}
		ct, _ = sSend.Encrypt([]byte("to the client"))
		if got, err := cRecv.Decrypt(ct); err != nil || !bytes.Equal(got, []byte("to the client")) {
			t.Fatalf("server to client, message %d: %q, %v", i, got, err)
		}
	}
}

func TestInitiatorRefusesBadMessage2AndMisuse(t *testing.T) {
	good := unhex(t, vecMsg2)
	for i := range good {
		ini, _ := newInitiator(unhex(t, vecPSK), []byte(Prologue), fixedEphemeral(t, vecInitiatorSeed))
		if _, err := ini.WriteMessage1(); err != nil {
			t.Fatal(err)
		}
		bad := append([]byte(nil), good...)
		bad[i] ^= 0x01
		if err := ini.ReadMessage2(bad); !errors.Is(err, ErrHandshake) {
			t.Errorf("byte %d changed: got %v, want ErrHandshake", i, err)
		}
	}
	ini, _ := newInitiator(unhex(t, vecPSK), []byte(Prologue), fixedEphemeral(t, vecInitiatorSeed))
	if err := ini.ReadMessage2(good); !errors.Is(err, ErrOrder) {
		t.Errorf("ReadMessage2 first: got %v", err)
	}
	if _, _, err := ini.Split(); !errors.Is(err, ErrOrder) {
		t.Errorf("Split first: got %v", err)
	}
	if _, err := ini.WriteMessage1(); err != nil {
		t.Fatal(err)
	}
	if _, err := ini.WriteMessage1(); !errors.Is(err, ErrOrder) {
		t.Errorf("WriteMessage1 twice: got %v", err)
	}
	if err := ini.ReadMessage2(good[:47]); !errors.Is(err, ErrHandshake) {
		t.Errorf("short message 2: got %v", err)
	}
	if _, err := NewInitiator(make([]byte, 31)); !errors.Is(err, ErrBadKey) {
		t.Errorf("short key: got %v", err)
	}
}
