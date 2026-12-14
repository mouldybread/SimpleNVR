package noise

import (
	"bytes"
	"crypto/ecdh"
	"encoding/hex"
	"errors"
	"math"
	"strings"
	"testing"
)

// The vectors come from an independent implementation of the Noise specification (a
// Python script using the cryptography package) run with these fixed inputs. They are
// not produced by the code under test. The ephemeral keys are the bytes 0x40..0x5f
// (initiator) and 0x60..0x7f (responder); the key is the bytes 0x00..0x1f.
const (
	vecPSK            = "000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f"
	vecResponderSeed  = "606162636465666768696a6b6c6d6e6f707172737475767778797a7b7c7d7e7f"
	vecMsg1           = "79a631eede1bf9c98f12032cdeadd0e7a079398fc786b88cc846ec89af85a51af6140b42e9427aa9d3e7d6d9506e1613"
	vecMsg2           = "675dd574ed7789310b3d2e7681f3790b466c773b1521fecf36577958371ea52f43bf1d9be0ab0d528c59d8bfc8f1d1d9"
	vecHandshakeHash  = "492f450127bf0fd9a38890888256b1b7a05718431fe0cd7868c30c128b157b46"
	vecI2R0           = "d464605b8ee3a01040728d7bfb2b8317c2178b218da742aa716b6b1bd208a106ee199fae4a"
	vecI2R1           = "10d234f7f62e2505e130806c8506c04ec9e3aad8ef75"
	vecR2I0           = "3e601871963b97abd842ddfe347d5e53f83b544f2e4e44755dac4f8b98d47f076de34676e2"
	vecR2I1           = "9d1254a37781a6a752e831e815d6f88b"
	vecMsg1OtherPSK   = "79a631eede1bf9c98f12032cdeadd0e7a079398fc786b88cc846ec89af85a51a9c4af141800644d3d49d1aa3744b28ae"
	vecMsg1OtherPrlg  = "79a631eede1bf9c98f12032cdeadd0e7a079398fc786b88cc846ec89af85a51aff117ff03338efc72bec5b877d5f6f9d"
)

func unhex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func fixedEphemeral(t *testing.T, seed string) func() (*ecdh.PrivateKey, error) {
	t.Helper()
	return func() (*ecdh.PrivateKey, error) { return ecdh.X25519().NewPrivateKey(unhex(t, seed)) }
}

func vectorResponder(t *testing.T) *Responder {
	t.Helper()
	r, err := newResponder(unhex(t, vecPSK), []byte(Prologue), fixedEphemeral(t, vecResponderSeed))
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestKnownAnswers(t *testing.T) {
	r := vectorResponder(t)
	if err := r.ReadMessage1(unhex(t, vecMsg1)); err != nil {
		t.Fatalf("ReadMessage1: %v", err)
	}
	msg2, err := r.WriteMessage2()
	if err != nil {
		t.Fatalf("WriteMessage2: %v", err)
	}
	if got := hex.EncodeToString(msg2); got != vecMsg2 {
		t.Fatalf("message 2 = %s\nwant      %s", got, vecMsg2)
	}
	if got := hex.EncodeToString(r.handshakeHash()); got != vecHandshakeHash {
		t.Fatalf("handshake hash = %s\nwant           %s", got, vecHandshakeHash)
	}
	recv, send, err := r.Split()
	if err != nil {
		t.Fatalf("Split: %v", err)
	}

	for i, c := range []struct{ ct, want string }{{vecI2R0, "hello from the client"}, {vecI2R1, "second"}} {
		got, err := recv.Decrypt(unhex(t, c.ct))
		if err != nil || string(got) != c.want {
			t.Fatalf("client message %d: %q, %v; want %q", i, got, err, c.want)
		}
	}
	for i, c := range []struct{ plain, want string }{{"hello from the server", vecR2I0}, {"", vecR2I1}} {
		got, err := send.Encrypt([]byte(c.plain))
		if err != nil || hex.EncodeToString(got) != c.want {
			t.Fatalf("server message %d = %x, %v; want %s", i, got, err, c.want)
		}
	}
}

func TestRepeatedMessageIsRefused(t *testing.T) {
	r := vectorResponder(t)
	if err := r.ReadMessage1(unhex(t, vecMsg1)); err != nil {
		t.Fatal(err)
	}
	if _, err := r.WriteMessage2(); err != nil {
		t.Fatal(err)
	}
	recv, _, err := r.Split()
	if err != nil {
		t.Fatal(err)
	}
	first := unhex(t, vecI2R0)
	if _, err := recv.Decrypt(first); err != nil {
		t.Fatal(err)
	}
	if _, err := recv.Decrypt(first); !errors.Is(err, ErrDecrypt) {
		t.Fatalf("a replayed message: got %v", err)
	}
}

func TestWrongKeyOrPrologueFails(t *testing.T) {
	for name, msg := range map[string]string{"other key": vecMsg1OtherPSK, "other prologue": vecMsg1OtherPrlg} {
		r := vectorResponder(t)
		if err := r.ReadMessage1(unhex(t, msg)); !errors.Is(err, ErrHandshake) {
			t.Errorf("%s: got %v, want ErrHandshake", name, err)
		}
	}
}

func TestEveryChangedByteInMessage1Fails(t *testing.T) {
	good := unhex(t, vecMsg1)
	for i := range good {
		bad := append([]byte(nil), good...)
		bad[i] ^= 0x01
		r := vectorResponder(t)
		if err := r.ReadMessage1(bad); !errors.Is(err, ErrHandshake) {
			t.Errorf("byte %d changed: got %v, want ErrHandshake", i, err)
		}
	}
}

func TestWrongSizeFails(t *testing.T) {
	good := unhex(t, vecMsg1)
	for _, msg := range [][]byte{nil, {}, good[:47], append(append([]byte(nil), good...), 0)} {
		r := vectorResponder(t)
		if err := r.ReadMessage1(msg); !errors.Is(err, ErrHandshake) {
			t.Errorf("size %d: got %v, want ErrHandshake", len(msg), err)
		}
	}
}

func TestStepsMustBeInOrderAndAFailureIsFinal(t *testing.T) {
	r := vectorResponder(t)
	if _, err := r.WriteMessage2(); !errors.Is(err, ErrOrder) {
		t.Errorf("WriteMessage2 first: got %v", err)
	}
	if _, _, err := r.Split(); !errors.Is(err, ErrOrder) {
		t.Errorf("Split first: got %v", err)
	}
	if err := r.ReadMessage1(unhex(t, vecMsg1)); err != nil {
		t.Fatal(err)
	}
	if err := r.ReadMessage1(unhex(t, vecMsg1)); !errors.Is(err, ErrOrder) {
		t.Errorf("ReadMessage1 twice: got %v", err)
	}
	if _, _, err := r.Split(); !errors.Is(err, ErrOrder) {
		t.Errorf("Split before WriteMessage2: got %v", err)
	}

	bad := vectorResponder(t)
	if err := bad.ReadMessage1(unhex(t, vecMsg1OtherPSK)); !errors.Is(err, ErrHandshake) {
		t.Fatal(err)
	}
	if err := bad.ReadMessage1(unhex(t, vecMsg1)); !errors.Is(err, ErrOrder) {
		t.Errorf("a failed Responder was used again: got %v", err)
	}
}

func TestAllZeroSecretIsRefused(t *testing.T) {
	priv, err := ecdh.X25519().NewPrivateKey(unhex(t, vecResponderSeed))
	if err != nil {
		t.Fatal(err)
	}
	zero, err := ecdh.X25519().NewPublicKey(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := dh(priv, zero); err == nil {
		t.Fatal("a low-order public key gave a usable secret")
	}
}

func TestEphemeralKeyIsFreshEachTime(t *testing.T) {
	seen := map[string]bool{}
	for i := 0; i < 3; i++ {
		r, err := NewResponder(unhex(t, vecPSK))
		if err != nil {
			t.Fatal(err)
		}
		// A real initiator is not needed: message 1 of the vector was made with the
		// same key, and the responder's own ephemeral key is what is compared.
		if err := r.ReadMessage1(unhex(t, vecMsg1)); err != nil {
			t.Fatal(err)
		}
		msg2, err := r.WriteMessage2()
		if err != nil {
			t.Fatal(err)
		}
		if len(msg2) != Message2Size {
			t.Fatalf("message 2 is %d bytes", len(msg2))
		}
		seen[string(msg2[:32])] = true
	}
	if len(seen) != 3 {
		t.Fatal("the responder reused an ephemeral key")
	}
}

func TestBadPSKSize(t *testing.T) {
	for _, n := range []int{0, 16, 31, 33, 64} {
		if _, err := NewResponder(make([]byte, n)); !errors.Is(err, ErrBadKey) {
			t.Errorf("%d-byte key: got %v", n, err)
		}
	}
}

func TestCipherTamperAndNonceLimit(t *testing.T) {
	r := vectorResponder(t)
	if err := r.ReadMessage1(unhex(t, vecMsg1)); err != nil {
		t.Fatal(err)
	}
	if _, err := r.WriteMessage2(); err != nil {
		t.Fatal(err)
	}
	recv, send, err := r.Split()
	if err != nil {
		t.Fatal(err)
	}
	bad := unhex(t, vecI2R0)
	bad[len(bad)-1] ^= 1
	if _, err := recv.Decrypt(bad); !errors.Is(err, ErrDecrypt) {
		t.Errorf("a tampered message: got %v", err)
	}
	if _, err := recv.Decrypt(bad[:10]); !errors.Is(err, ErrDecrypt) {
		t.Errorf("a short message: got %v", err)
	}
	send.n = math.MaxUint64
	if _, err := send.Encrypt([]byte("x")); !errors.Is(err, ErrNonce) {
		t.Errorf("Encrypt at the nonce limit: got %v", err)
	}
	recv.n = math.MaxUint64
	if _, err := recv.Decrypt(unhex(t, vecI2R0)); !errors.Is(err, ErrNonce) {
		t.Errorf("Decrypt at the nonce limit: got %v", err)
	}
}

func TestEncryptAddsTheTag(t *testing.T) {
	r := vectorResponder(t)
	if err := r.ReadMessage1(unhex(t, vecMsg1)); err != nil {
		t.Fatal(err)
	}
	if _, err := r.WriteMessage2(); err != nil {
		t.Fatal(err)
	}
	_, send, _ := r.Split()
	for _, n := range []int{0, 1, 100, 65535} {
		ct, err := send.Encrypt(make([]byte, n))
		if err != nil || len(ct) != n+Overhead {
			t.Errorf("%d bytes: got %d bytes, %v", n, len(ct), err)
		}
	}
}

func TestKeyEncoding(t *testing.T) {
	k, err := GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	b, err := DecodeKey(k)
	if err != nil || len(b) != KeySize {
		t.Fatalf("a generated key did not decode: %v", err)
	}
	k2, _ := GenerateKey()
	if k == k2 {
		t.Fatal("two generated keys are the same")
	}
	for name, bad := range map[string]string{
		"empty":     "",
		"not base64": "!!!!",
		"short":     "AAAA",
		"long":      strings.Repeat("A", 48),
		"all zero":  "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=",
		"urlsafe":   strings.Repeat("_", 43) + "=",
	} {
		if _, err := DecodeKey(bad); !errors.Is(err, ErrBadKey) {
			t.Errorf("%s: got %v", name, err)
		}
	}
	if err := func() error { _, err := DecodeKey("secret-text"); return err }(); err == nil || strings.Contains(err.Error(), "secret-text") {
		t.Errorf("the error repeated the key: %v", err)
	}
	if !bytes.Equal(b, b) {
		t.Fatal()
	}
}
