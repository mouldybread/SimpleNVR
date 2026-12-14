// Package noise is the responder half of Noise_NNpsk0_25519_ChaChaPoly_SHA256, the
// handshake ESPHome's native API uses, written from the Noise specification (revision
// 34) and checked against vectors made with an independent implementation. It does
// not know about ESPHome's frames; that is the job of the caller.
//
// The handshake is two messages. The initiator sends the pre-shared key mixed in, its
// ephemeral key and an empty encrypted payload (48 bytes). The responder answers with
// its ephemeral key and an empty encrypted payload (48 bytes). Both sides then hold
// two ciphers, one for each direction.
package noise

import (
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"math"

	"golang.org/x/crypto/chacha20poly1305"
)

const (
	// KeySize is the size of the pre-shared key.
	KeySize = 32
	// Overhead is what encryption adds to a message: the authentication tag.
	Overhead = 16
	// Message1Size and Message2Size are the sizes of the two handshake messages.
	Message1Size = 32 + Overhead
	Message2Size = 32 + Overhead

	// Prologue is mixed into the handshake by both sides; a client with another
	// prologue fails the handshake.
	Prologue = "NoiseAPIInit\x00\x00"

	protocolName = "Noise_NNpsk0_25519_ChaChaPoly_SHA256"
)

var (
	// ErrHandshake is returned when a handshake message is the wrong size, is not
	// authentic (the usual cause is a different key) or has a bad public key. It says
	// nothing more, so it cannot be used to tell what was wrong.
	ErrHandshake = errors.New("noise: handshake failed")
	// ErrOrder is returned when the steps are called out of order or a Responder is
	// used again after a failure.
	ErrOrder = errors.New("noise: handshake step out of order")
	// ErrDecrypt is returned for a message that is not authentic.
	ErrDecrypt = errors.New("noise: message is not authentic")
	// ErrNonce is returned when a cipher has used up its nonces.
	ErrNonce = errors.New("noise: nonces used up")
)

// symmetric is the Noise SymmetricState and the CipherState inside it.
type symmetric struct {
	ck, h  [32]byte
	k      [32]byte
	hasKey bool
	n      uint64
}

func newSymmetric(prologue []byte) *symmetric {
	s := &symmetric{}
	// The protocol name is longer than 32 bytes, so it is hashed.
	s.h = sha256.Sum256([]byte(protocolName))
	s.ck = s.h
	s.mixHash(prologue)
	return s
}

func (s *symmetric) mixHash(data []byte) {
	h := sha256.New()
	h.Write(s.h[:])
	h.Write(data)
	h.Sum(s.h[:0])
}

func hmacSum(key []byte, parts ...[]byte) [32]byte {
	m := hmac.New(sha256.New, key)
	for _, p := range parts {
		m.Write(p)
	}
	var out [32]byte
	m.Sum(out[:0])
	return out
}

// hkdf is the Noise HKDF with HMAC-SHA256, returning three outputs.
func hkdf(ck [32]byte, ikm []byte) (o1, o2, o3 [32]byte) {
	temp := hmacSum(ck[:], ikm)
	o1 = hmacSum(temp[:], []byte{1})
	o2 = hmacSum(temp[:], o1[:], []byte{2})
	o3 = hmacSum(temp[:], o2[:], []byte{3})
	return
}

func (s *symmetric) mixKey(ikm []byte) {
	o1, o2, _ := hkdf(s.ck, ikm)
	s.ck, s.k, s.hasKey, s.n = o1, o2, true, 0
}

func (s *symmetric) mixKeyAndHash(ikm []byte) {
	o1, o2, o3 := hkdf(s.ck, ikm)
	s.ck = o1
	s.mixHash(o2[:])
	s.k, s.hasKey, s.n = o3, true, 0
}

func aeadNonce(n uint64) []byte {
	var nonce [12]byte
	binary.LittleEndian.PutUint64(nonce[4:], n)
	return nonce[:]
}

func newAEAD(k [32]byte) cipher.AEAD {
	// New only fails for a key that is not 32 bytes.
	a, err := chacha20poly1305.New(k[:])
	if err != nil {
		panic(err)
	}
	return a
}

func (s *symmetric) encryptAndHash(plaintext []byte) ([]byte, error) {
	if !s.hasKey {
		s.mixHash(plaintext)
		return append([]byte(nil), plaintext...), nil
	}
	if s.n == math.MaxUint64 {
		return nil, ErrNonce
	}
	ct := newAEAD(s.k).Seal(nil, aeadNonce(s.n), plaintext, s.h[:])
	s.n++
	s.mixHash(ct)
	return ct, nil
}

func (s *symmetric) decryptAndHash(ciphertext []byte) ([]byte, error) {
	if !s.hasKey {
		s.mixHash(ciphertext)
		return append([]byte(nil), ciphertext...), nil
	}
	if s.n == math.MaxUint64 {
		return nil, ErrNonce
	}
	pt, err := newAEAD(s.k).Open(nil, aeadNonce(s.n), ciphertext, s.h[:])
	if err != nil {
		return nil, ErrHandshake
	}
	s.n++
	s.mixHash(ciphertext)
	return pt, nil
}

func (s *symmetric) wipe() { *s = symmetric{} }

// Cipher protects the messages in one direction after the handshake. It is not safe
// for use by more than one goroutine at a time.
type Cipher struct {
	aead cipher.AEAD
	n    uint64
}

func newCipher(k [32]byte) *Cipher { return &Cipher{aead: newAEAD(k)} }

// Encrypt returns the plaintext encrypted and authenticated, 16 bytes longer.
func (c *Cipher) Encrypt(plaintext []byte) ([]byte, error) {
	if c.n == math.MaxUint64 {
		return nil, ErrNonce
	}
	out := c.aead.Seal(nil, aeadNonce(c.n), plaintext, nil)
	c.n++
	return out, nil
}

// Decrypt returns the plaintext of the next message. A message that is not authentic,
// repeated, dropped or out of order is an error, and the cipher must not be used
// again.
func (c *Cipher) Decrypt(ciphertext []byte) ([]byte, error) {
	if c.n == math.MaxUint64 {
		return nil, ErrNonce
	}
	pt, err := c.aead.Open(nil, aeadNonce(c.n), ciphertext, nil)
	if err != nil {
		return nil, ErrDecrypt
	}
	c.n++
	return pt, nil
}

const (
	stepNew = iota
	stepRead
	stepWritten
	stepDone
)

// Responder is the server side of one handshake. It is used once: ReadMessage1,
// WriteMessage2, Split.
type Responder struct {
	sym       *symmetric
	psk       [KeySize]byte
	ephemeral func() (*ecdh.PrivateKey, error)
	re        *ecdh.PublicKey
	step      int
	failed    bool
}

// NewResponder starts a handshake with the pre-shared key.
func NewResponder(psk []byte) (*Responder, error) {
	return newResponder(psk, []byte(Prologue), func() (*ecdh.PrivateKey, error) {
		return ecdh.X25519().GenerateKey(rand.Reader)
	})
}

func newResponder(psk, prologue []byte, ephemeral func() (*ecdh.PrivateKey, error)) (*Responder, error) {
	if len(psk) != KeySize {
		return nil, ErrBadKey
	}
	r := &Responder{sym: newSymmetric(prologue), ephemeral: ephemeral}
	copy(r.psk[:], psk)
	return r, nil
}

func (r *Responder) fail(err error) error {
	r.failed = true
	r.sym.wipe()
	r.psk = [KeySize]byte{}
	return err
}

// ReadMessage1 reads the initiator's message: its ephemeral key and an empty payload
// authenticated under the pre-shared key. Any other size, a bad key or a wrong tag is
// ErrHandshake, and the Responder cannot be used again.
func (r *Responder) ReadMessage1(msg []byte) error {
	if r.failed || r.step != stepNew {
		return ErrOrder
	}
	if len(msg) != Message1Size {
		return r.fail(ErrHandshake)
	}
	// Token psk, then token e (which also mixes the key into the chaining key, as the
	// pattern has a psk).
	r.sym.mixKeyAndHash(r.psk[:])
	r.psk = [KeySize]byte{}
	re, err := ecdh.X25519().NewPublicKey(msg[:32])
	if err != nil {
		return r.fail(ErrHandshake)
	}
	r.sym.mixHash(msg[:32])
	r.sym.mixKey(msg[:32])
	if _, err := r.sym.decryptAndHash(msg[32:]); err != nil {
		return r.fail(ErrHandshake)
	}
	r.re = re
	r.step = stepRead
	return nil
}

// WriteMessage2 returns the responder's message: its ephemeral key and an empty
// payload. It fails if the shared secret is not usable.
func (r *Responder) WriteMessage2() ([]byte, error) {
	if r.failed || r.step != stepRead {
		return nil, ErrOrder
	}
	e, err := r.ephemeral()
	if err != nil {
		return nil, r.fail(err)
	}
	pub := e.PublicKey().Bytes()
	r.sym.mixHash(pub)
	r.sym.mixKey(pub)
	dh, err := dh(e, r.re)
	if err != nil {
		return nil, r.fail(ErrHandshake)
	}
	r.sym.mixKey(dh)
	ct, err := r.sym.encryptAndHash(nil)
	if err != nil {
		return nil, r.fail(err)
	}
	r.step = stepWritten
	return append(pub, ct...), nil
}

// dh is X25519. It returns an error for a public key that gives the all-zero secret.
func dh(priv *ecdh.PrivateKey, pub *ecdh.PublicKey) ([]byte, error) {
	return priv.ECDH(pub)
}

// Split returns the two ciphers: recv for messages from the initiator and send for
// messages to it. It ends the handshake and wipes its state.
func (r *Responder) Split() (recv, send *Cipher, err error) {
	if r.failed || r.step != stepWritten {
		return nil, nil, ErrOrder
	}
	o1, o2, _ := hkdf(r.sym.ck, nil)
	recv, send = newCipher(o1), newCipher(o2)
	r.sym.wipe()
	r.step = stepDone
	return recv, send, nil
}

// handshakeHash is the handshake hash, for tests.
func (r *Responder) handshakeHash() []byte { return append([]byte(nil), r.sym.h[:]...) }
