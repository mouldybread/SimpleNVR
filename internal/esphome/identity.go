package esphome

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"strings"

	"simplenvr/internal/esphome/proto"
)

// Identity is the device name and MAC address Home Assistant sees. It is made once
// and kept in a file next to the login file (mode 0600), not in cameras.json.
type Identity struct {
	Name string `json:"name"`
	MAC  string `json:"mac"`
}

const maxIdentityFileSize = 4096

var (
	// ErrUnsafeIdentityFile is returned for a symlink, a file that is not a regular
	// file, a file other users can read, or a file that is too large.
	ErrUnsafeIdentityFile = errors.New("esphome: identity file is not safe to use")
	errBadIdentity        = errors.New("esphome: invalid device identity")
)

// NewIdentity makes a name like simplenvr-0a1b and a random locally administered
// unicast MAC address.
func NewIdentity() (Identity, error) {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return Identity{}, err
	}
	mac := b[2:8]
	mac[0] = mac[0]&^0x01 | 0x02
	return Identity{
		Name: "simplenvr-" + hex.EncodeToString(b[:2]),
		MAC:  fmt.Sprintf("%02X:%02X:%02X:%02X:%02X:%02X", mac[0], mac[1], mac[2], mac[3], mac[4], mac[5]),
	}, nil
}

func (i Identity) validate() error {
	if n := len(i.Name); n == 0 || n > proto.MaxName {
		return errBadIdentity
	}
	for k := 0; k < len(i.Name); k++ {
		c := i.Name[k]
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') {
			return errBadIdentity
		}
	}
	hw, err := net.ParseMAC(i.MAC)
	if err != nil || len(hw) != 6 || strings.Count(i.MAC, ":") != 5 {
		return errBadIdentity
	}
	return nil
}

// LoadOrCreateIdentity reads the identity file, or makes one when the file does
// not exist. An unsafe or invalid file is an error and is never replaced.
func LoadOrCreateIdentity(path string) (Identity, error) {
	id, err := loadIdentity(path)
	if err == nil {
		return id, nil
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return Identity{}, err
	}
	return createIdentity(path)
}

func loadIdentity(path string) (Identity, error) {
	fi, err := os.Lstat(path)
	if err != nil {
		return Identity{}, err
	}
	if !fi.Mode().IsRegular() || fi.Mode().Perm()&0o077 != 0 || fi.Size() > maxIdentityFileSize {
		return Identity{}, ErrUnsafeIdentityFile
	}
	f, err := os.Open(path)
	if err != nil {
		return Identity{}, err
	}
	defer f.Close()
	fi2, err := f.Stat()
	if err != nil {
		return Identity{}, err
	}
	if !os.SameFile(fi, fi2) {
		return Identity{}, ErrUnsafeIdentityFile
	}
	raw, err := io.ReadAll(io.LimitReader(f, maxIdentityFileSize+1))
	if err != nil {
		return Identity{}, err
	}
	if len(raw) > maxIdentityFileSize {
		return Identity{}, ErrUnsafeIdentityFile
	}
	var id Identity
	if err := json.Unmarshal(raw, &id); err != nil {
		return Identity{}, errBadIdentity
	}
	if err := id.validate(); err != nil {
		return Identity{}, err
	}
	return id, nil
}

// createIdentity writes a temporary file and links it into place, so a reader never
// sees a partly written file and a second writer cannot replace the first.
func createIdentity(path string) (Identity, error) {
	id, err := NewIdentity()
	if err != nil {
		return Identity{}, err
	}
	raw, err := json.Marshal(id)
	if err != nil {
		return Identity{}, err
	}
	raw = append(raw, '\n')
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return Identity{}, err
	}
	suffix := make([]byte, 6)
	if _, err := rand.Read(suffix); err != nil {
		return Identity{}, err
	}
	tmp := filepath.Join(dir, ".esphome-"+hex.EncodeToString(suffix)+".tmp")
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return Identity{}, err
	}
	_, werr := f.Write(raw)
	if werr == nil {
		werr = f.Sync()
	}
	cerr := f.Close()
	if werr != nil || cerr != nil {
		os.Remove(tmp)
		if werr != nil {
			return Identity{}, werr
		}
		return Identity{}, cerr
	}
	linkErr := os.Link(tmp, path)
	if linkErr == nil {
		os.Remove(tmp)
		return id, nil
	}
	if errors.Is(linkErr, fs.ErrExist) {
		os.Remove(tmp)
		return loadIdentity(path)
	}
	// Some file systems have no hard links. Fall back to a rename, only when nothing
	// is at the path.
	if _, statErr := os.Lstat(path); errors.Is(statErr, fs.ErrNotExist) {
		if renameErr := os.Rename(tmp, path); renameErr == nil {
			return id, nil
		}
	}
	os.Remove(tmp)
	return Identity{}, linkErr
}
