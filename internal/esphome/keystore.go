package esphome

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"simplenvr/internal/esphome/noise"
)

// The pre-shared key is kept in its own file (mode 0600), next to the identity file.
// It holds the key as 44 characters of base64 and a line break, the text a person
// enters in Home Assistant. It is made the first time it is needed.

const maxKeyFileSize = 256

var (
	// ErrUnsafeKeyFile is returned for a symlink, a file that is not a regular file, a
	// file other users can read, or a file that is too large. Such a file is never
	// read, replaced or removed.
	ErrUnsafeKeyFile = errors.New("esphome: key file is not safe to use")
	// ErrBadKeyFile is returned when the file does not hold a valid key. It is not
	// replaced on its own, because a new key would silently lock every client out;
	// Regenerate replaces it on purpose.
	ErrBadKeyFile = errors.New("esphome: key file does not hold a valid key")
)

// KeyStore reads, makes and replaces the key file. Errors never contain the key.
type KeyStore struct {
	path string
	mu   sync.Mutex
}

// NewKeyStore returns a store for the file at path. It touches nothing until used.
func NewKeyStore(path string) *KeyStore { return &KeyStore{path: path} }

// Key returns the key, making the file if there is none. The slice is new each time
// and belongs to the caller, who wipes it; this is what Config.KeySource wants.
func (k *KeyStore) Key() ([]byte, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	key, err := readKeyFile(k.path)
	if err == nil {
		return key, nil
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	text, err := noise.GenerateKey()
	if err != nil {
		return nil, err
	}
	if err := writeKeyFile(k.path, text, false); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return readKeyFile(k.path)
		}
		return nil, err
	}
	return noise.DecodeKey(text)
}

// Text returns the key as base64, making the file if there is none.
func (k *KeyStore) Text() (string, error) {
	key, err := k.Key()
	if err != nil {
		return "", err
	}
	defer clear(key)
	return base64.StdEncoding.EncodeToString(key), nil
}

// Regenerate saves a new key and returns it as base64. The old key stops working at
// the next handshake. The new key is on disk before this returns, so the caller can
// then close the clients that use the old one and any that come back at once meet
// the new key. A file that is not safe is refused and left alone; a file that holds
// something invalid is replaced.
func (k *KeyStore) Regenerate() (string, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	fi, err := os.Lstat(k.path)
	exists := err == nil
	if exists {
		if err := checkKeyFileInfo(fi); err != nil {
			return "", err
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	text, err := noise.GenerateKey()
	if err != nil {
		return "", err
	}
	if err := writeKeyFile(k.path, text, exists); err != nil {
		return "", err
	}
	return text, nil
}

func checkKeyFileInfo(fi fs.FileInfo) error {
	if !fi.Mode().IsRegular() || fi.Mode().Perm()&0o077 != 0 || fi.Size() > maxKeyFileSize {
		return ErrUnsafeKeyFile
	}
	return nil
}

func readKeyFile(path string) ([]byte, error) {
	fi, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if err := checkKeyFileInfo(fi); err != nil {
		return nil, err
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	fi2, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !os.SameFile(fi, fi2) {
		return nil, ErrUnsafeKeyFile
	}
	raw, err := io.ReadAll(io.LimitReader(f, maxKeyFileSize+1))
	if err != nil {
		return nil, err
	}
	defer clear(raw)
	if len(raw) > maxKeyFileSize {
		return nil, ErrUnsafeKeyFile
	}
	key, err := noise.DecodeKey(strings.TrimSuffix(string(raw), "\n"))
	if err != nil {
		return nil, ErrBadKeyFile
	}
	return key, nil
}

// writeKeyFile writes a temporary file and then links it into place (or, with
// replace, renames it over the old file), so a reader never sees a partly written
// file and, without replace, a second writer cannot replace the first. It returns
// fs.ErrExist when another file won.
func writeKeyFile(path, text string, replace bool) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	suffix := make([]byte, 6)
	if _, err := rand.Read(suffix); err != nil {
		return err
	}
	tmp := filepath.Join(dir, ".esphome-key-"+hex.EncodeToString(suffix)+".tmp")
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, werr := f.WriteString(text + "\n")
	if werr == nil {
		werr = f.Sync()
	}
	cerr := f.Close()
	if werr != nil || cerr != nil {
		os.Remove(tmp)
		if werr != nil {
			return werr
		}
		return cerr
	}
	if replace {
		if err := os.Rename(tmp, path); err != nil {
			os.Remove(tmp)
			return err
		}
		return nil
	}
	linkErr := os.Link(tmp, path)
	if linkErr == nil {
		os.Remove(tmp)
		return nil
	}
	if errors.Is(linkErr, fs.ErrExist) {
		os.Remove(tmp)
		return fs.ErrExist
	}
	// Some file systems have no hard links. Fall back to a rename, only when nothing
	// is at the path.
	if _, statErr := os.Lstat(path); errors.Is(statErr, fs.ErrNotExist) {
		if renameErr := os.Rename(tmp, path); renameErr == nil {
			return nil
		}
	}
	os.Remove(tmp)
	return linkErr
}
