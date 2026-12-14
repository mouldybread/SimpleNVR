package noise

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
)

// ErrBadKey is returned for a key that is not exactly 32 bytes in standard base64 with
// padding (44 characters), or is all zero (the value ESPHome uses for a device that has
// no key; it is never a usable key).
var ErrBadKey = errors.New("noise: the key must be 32 random bytes in base64")

// keyTextLen is the length of 32 bytes in standard base64 with padding.
const keyTextLen = 44

// GenerateKey makes a random key and returns it in base64, the form ESPHome and
// Home Assistant use.
func GenerateKey() (string, error) {
	b := make([]byte, KeySize)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(b), nil
}

// DecodeKey reads a key in base64. It accepts only the exact text GenerateKey makes:
// 44 characters, the standard alphabet, padding, and zero bits where the last
// character has spare ones. Spaces and line breaks are refused (Go's decoder would
// skip a line break). The error never contains the text it was given.
func DecodeKey(s string) ([]byte, error) {
	if len(s) != keyTextLen {
		return nil, ErrBadKey
	}
	b, err := base64.StdEncoding.Strict().DecodeString(s)
	if err != nil || len(b) != KeySize {
		return nil, ErrBadKey
	}
	if subtle.ConstantTimeCompare(b, make([]byte, KeySize)) == 1 {
		return nil, ErrBadKey
	}
	return b, nil
}
