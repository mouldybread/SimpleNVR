package noise

import (
	"crypto/ecdh"
	"crypto/rand"
)

// Initiator is the client side of one handshake. SimpleNVR is never a client; this
// exists so tests can talk to the server through the real protocol and so the
// known-answer vectors check both halves. It is used once: WriteMessage1,
// ReadMessage2, Split.
type Initiator struct {
	sym       *symmetric
	psk       [KeySize]byte
	ephemeral func() (*ecdh.PrivateKey, error)
	e         *ecdh.PrivateKey
	step      int
	failed    bool
}

// NewInitiator starts a handshake with the pre-shared key.
func NewInitiator(psk []byte) (*Initiator, error) {
	return newInitiator(psk, []byte(Prologue), func() (*ecdh.PrivateKey, error) {
		return ecdh.X25519().GenerateKey(rand.Reader)
	})
}

func newInitiator(psk, prologue []byte, ephemeral func() (*ecdh.PrivateKey, error)) (*Initiator, error) {
	if len(psk) != KeySize {
		return nil, ErrBadKey
	}
	i := &Initiator{sym: newSymmetric(prologue), ephemeral: ephemeral}
	copy(i.psk[:], psk)
	return i, nil
}

func (i *Initiator) fail(err error) error {
	i.failed = true
	i.sym.wipe()
	i.psk = [KeySize]byte{}
	return err
}

// WriteMessage1 returns the first message: the ephemeral key and an empty payload
// authenticated under the pre-shared key.
func (i *Initiator) WriteMessage1() ([]byte, error) {
	if i.failed || i.step != stepNew {
		return nil, ErrOrder
	}
	e, err := i.ephemeral()
	if err != nil {
		return nil, i.fail(err)
	}
	i.e = e
	i.sym.mixKeyAndHash(i.psk[:])
	i.psk = [KeySize]byte{}
	pub := e.PublicKey().Bytes()
	i.sym.mixHash(pub)
	i.sym.mixKey(pub)
	ct, err := i.sym.encryptAndHash(nil)
	if err != nil {
		return nil, i.fail(err)
	}
	i.step = stepRead
	return append(pub, ct...), nil
}

// ReadMessage2 reads the responder's message. A wrong size or a message that is not
// authentic is ErrHandshake.
func (i *Initiator) ReadMessage2(msg []byte) error {
	if i.failed || i.step != stepRead {
		return ErrOrder
	}
	if len(msg) != Message2Size {
		return i.fail(ErrHandshake)
	}
	re, err := ecdh.X25519().NewPublicKey(msg[:32])
	if err != nil {
		return i.fail(ErrHandshake)
	}
	i.sym.mixHash(msg[:32])
	i.sym.mixKey(msg[:32])
	secret, err := dh(i.e, re)
	if err != nil {
		return i.fail(ErrHandshake)
	}
	i.sym.mixKey(secret)
	if _, err := i.sym.decryptAndHash(msg[32:]); err != nil {
		return i.fail(ErrHandshake)
	}
	i.step = stepWritten
	return nil
}

// Split returns the two ciphers: send for messages to the responder and recv for
// messages from it.
func (i *Initiator) Split() (send, recv *Cipher, err error) {
	if i.failed || i.step != stepWritten {
		return nil, nil, ErrOrder
	}
	o1, o2, _ := hkdf(i.sym.ck, nil)
	send, recv = newCipher(o1), newCipher(o2)
	i.sym.wipe()
	i.step = stepDone
	return send, recv, nil
}
