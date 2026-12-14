package noise

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
)

// ErrBadKey is returned for a key that is not 32 bytes of standard base64, or is all
// zero (the value ESPHome clients use to ask a device to provision a key; it is never
// a usable key).
var ErrBadKey = errors.New("noise: the key must be 32 random bytes in base64")

// GenerateKey makes a random key and returns it in base64, the form ESPHome and
// Home Assistant use.
func GenerateKey() (string, error) {
	b := make([]byte, KeySize)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(b), nil
}

// DecodeKey reads a key in base64. The error never contains the text it was given.
func DecodeKey(s string) ([]byte, error) {
	b, err := base64.StdEncoding.DecodeString(s)
	if err != nil || len(b) != KeySize {
		return nil, ErrBadKey
	}
	if subtle.ConstantTimeCompare(b, make([]byte, KeySize)) == 1 {
		return nil, ErrBadKey
	}
	return b, nil
}
