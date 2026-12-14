package noise

import (
	"errors"
	"testing"
)

func TestPrologueFollowsTheHello(t *testing.T) {
	if got := string(PrologueFor(nil)); got != Prologue {
		t.Fatalf("an empty hello gave %q, want %q", got, Prologue)
	}
	if got := string(PrologueFor([]byte("abc"))); got != "NoiseAPIInit\x00\x03abc" {
		t.Fatalf("PrologueFor(abc) = %q", got)
	}
	big := make([]byte, 300)
	if got := PrologueFor(big); got[12] != 0x01 || got[13] != 0x2c || len(got) != 14+300 {
		t.Fatalf("a 300-byte hello: size bytes %x %x, length %d", got[12], got[13], len(got))
	}
}

func TestHandshakeWithANonEmptyHello(t *testing.T) {
	psk := unhex(t, vecPSK)
	hello := []byte("abc")
	ini, err := NewInitiatorForHello(psk, hello)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := NewResponderForHello(psk, hello)
	if err != nil {
		t.Fatal(err)
	}
	m1, err := ini.WriteMessage1()
	if err != nil {
		t.Fatal(err)
	}
	if err := resp.ReadMessage1(m1); err != nil {
		t.Fatalf("same hello: %v", err)
	}
	m2, err := resp.WriteMessage2()
	if err != nil {
		t.Fatal(err)
	}
	if err := ini.ReadMessage2(m2); err != nil {
		t.Fatal(err)
	}

	other, _ := NewInitiatorForHello(psk, nil)
	resp2, _ := NewResponderForHello(psk, hello)
	m1, _ = other.WriteMessage1()
	if err := resp2.ReadMessage1(m1); !errors.Is(err, ErrHandshake) {
		t.Fatalf("a client with another prologue: got %v, want ErrHandshake", err)
	}
}
