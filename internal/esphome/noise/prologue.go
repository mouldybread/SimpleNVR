package noise

import (
	"crypto/ecdh"
	"crypto/rand"
)

const prologueLabel = "NoiseAPIInit"

// PrologueFor returns the prologue for a client hello: the label, the size of the
// hello in two bytes (big endian) and the hello itself, the way ESPHome builds it from
// what it received. An empty hello, which is what aioesphomeapi sends, gives Prologue.
// The size of the hello must fit in 16 bits; the server accepts at most 128 bytes.
func PrologueFor(hello []byte) []byte {
	out := make([]byte, 0, len(prologueLabel)+2+len(hello))
	out = append(out, prologueLabel...)
	out = append(out, byte(len(hello)>>8), byte(len(hello)))
	return append(out, hello...)
}

func randomEphemeral() (*ecdh.PrivateKey, error) {
	return ecdh.X25519().GenerateKey(rand.Reader)
}

// NewResponderForHello starts a handshake whose prologue follows the hello the client
// sent.
func NewResponderForHello(psk, hello []byte) (*Responder, error) {
	return newResponder(psk, PrologueFor(hello), randomEphemeral)
}

// NewInitiatorForHello starts a handshake whose prologue follows the hello the client
// sends.
func NewInitiatorForHello(psk, hello []byte) (*Initiator, error) {
	return newInitiator(psk, PrologueFor(hello), randomEphemeral)
}
