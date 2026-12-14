package esphome

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"simplenvr/internal/esphome/noise"
)

func keyPath(t *testing.T) string {
	t.Helper()
	return filepath.Join(t.TempDir(), "sub", "esphome.key")
}

func TestKeyIsMadeOnFirstUseAndKept(t *testing.T) {
	path := keyPath(t)
	text, err := NewKeyStore(path).Text()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := noise.DecodeKey(text); err != nil || len(text) != 44 {
		t.Fatalf("made key %q: %v", text, err)
	}
	fi, err := os.Lstat(path)
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("key file: %v, %v", fi, err)
	}
	di, err := os.Lstat(filepath.Dir(path))
	if err != nil || di.Mode().Perm()&0o077 != 0 {
		t.Fatalf("directory: %v, %v", di, err)
	}
	again, err := NewKeyStore(path).Text()
	if err != nil || again != text {
		t.Fatalf("a second store read %q, %v; want %q", again, err, text)
	}
}

func TestKeyIsANewSliceEachTime(t *testing.T) {
	ks := NewKeyStore(keyPath(t))
	k1, err := ks.Key()
	if err != nil {
		t.Fatal(err)
	}
	clear(k1)
	k2, err := ks.Key()
	if err != nil || allZero(k2) || len(k2) != noise.KeySize {
		t.Fatalf("wiping a returned key changed the stored one: %x, %v", k2, err)
	}
}

func TestRegenerateReplacesTheKey(t *testing.T) {
	path := keyPath(t)
	ks := NewKeyStore(path)
	first, err := ks.Text()
	if err != nil {
		t.Fatal(err)
	}
	second, err := ks.Regenerate()
	if err != nil || second == first {
		t.Fatalf("Regenerate = %q, %v (old %q)", second, err, first)
	}
	if got, err := ks.Text(); err != nil || got != second {
		t.Fatalf("after Regenerate the key is %q, %v; want %q", got, err, second)
	}
	if got, err := NewKeyStore(path).Text(); err != nil || got != second {
		t.Fatalf("a new store reads %q, %v", got, err)
	}
	fi, err := os.Lstat(path)
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("key file after Regenerate: %v, %v", fi, err)
	}
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil || len(entries) != 1 {
		t.Fatalf("files left in the directory: %v, %v", entries, err)
	}
}

func TestRegenerateMakesTheFileWhenThereIsNone(t *testing.T) {
	path := keyPath(t)
	text, err := NewKeyStore(path).Regenerate()
	if err != nil {
		t.Fatal(err)
	}
	if got, err := NewKeyStore(path).Text(); err != nil || got != text {
		t.Fatalf("read %q, %v; want %q", got, err, text)
	}
}

func TestUnsafeKeyFilesAreRefusedAndLeftAlone(t *testing.T) {
	valid := "AQIDBAUGBwgJCgsMDQ4PEBESExQVFhcYGRobHB0eHyA=\n"
	makers := map[string]func(t *testing.T, path string){
		"readable by others": func(t *testing.T, path string) {
			if err := os.WriteFile(path, []byte(valid), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(path, 0o644); err != nil {
				t.Fatal(err)
			}
		},
		"symlink": func(t *testing.T, path string) {
			real := path + ".real"
			if err := os.WriteFile(real, []byte(valid), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(real, path); err != nil {
				t.Skipf("no symlinks here: %v", err)
			}
		},
		"directory": func(t *testing.T, path string) {
			if err := os.Mkdir(path, 0o700); err != nil {
				t.Fatal(err)
			}
		},
		"too large": func(t *testing.T, path string) {
			if err := os.WriteFile(path, []byte(strings.Repeat("A", 300)), 0o600); err != nil {
				t.Fatal(err)
			}
		},
	}
	for name, make := range makers {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "esphome.key")
			make(t, path)
			before, _ := os.Lstat(path)
			ks := NewKeyStore(path)
			if _, err := ks.Key(); !errors.Is(err, ErrUnsafeKeyFile) {
				t.Errorf("Key: got %v, want ErrUnsafeKeyFile", err)
			}
			if _, err := ks.Regenerate(); !errors.Is(err, ErrUnsafeKeyFile) {
				t.Errorf("Regenerate: got %v, want ErrUnsafeKeyFile", err)
			}
			after, err := os.Lstat(path)
			if err != nil || !os.SameFile(before, after) || before.Mode() != after.Mode() {
				t.Errorf("the unsafe file was changed: %v -> %v, %v", before, after, err)
			}
		})
	}
}

func TestInvalidKeyFileIsNotReplacedByKeyButByRegenerate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "esphome.key")
	const secret = "SECRETSECRETSECRETSECRETSECRETSECRETSECRET"
	if err := os.WriteFile(path, []byte(secret+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	ks := NewKeyStore(path)
	_, err := ks.Key()
	if !errors.Is(err, ErrBadKeyFile) {
		t.Fatalf("Key: got %v, want ErrBadKeyFile", err)
	}
	if strings.Contains(err.Error(), secret) {
		t.Fatalf("the error repeats the file: %v", err)
	}
	raw, _ := os.ReadFile(path)
	if string(raw) != secret+"\n" {
		t.Fatalf("Key replaced an invalid file: %q", raw)
	}
	text, err := ks.Regenerate()
	if err != nil {
		t.Fatalf("Regenerate: %v", err)
	}
	if got, err := ks.Text(); err != nil || got != text {
		t.Fatalf("after Regenerate: %q, %v", got, err)
	}
}

func TestKeyFileTextMustBeExact(t *testing.T) {
	const good = "AQIDBAUGBwgJCgsMDQ4PEBESExQVFhcYGRobHB0eHyA="
	for name, content := range map[string]string{
		"no line break": good,
		"line break":    good + "\n",
	} {
		path := filepath.Join(t.TempDir(), "esphome.key")
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if got, err := NewKeyStore(path).Text(); err != nil || got != good {
			t.Errorf("%s: %q, %v", name, got, err)
		}
	}
	for name, content := range map[string]string{
		"return and line break": good + "\r\n",
		"two line breaks":       good + "\n\n",
		"leading space":         " " + good,
		"empty":                 "",
	} {
		path := filepath.Join(t.TempDir(), "esphome.key")
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := NewKeyStore(path).Key(); !errors.Is(err, ErrBadKeyFile) {
			t.Errorf("%s: got %v, want ErrBadKeyFile", name, err)
		}
	}
}

func TestFirstUseByManyAgrees(t *testing.T) {
	path := keyPath(t)
	const n = 8
	keys := make([][]byte, n)
	errs := make([]error, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			keys[i], errs[i] = NewKeyStore(path).Key()
		}()
	}
	wg.Wait()
	for i := 0; i < n; i++ {
		if errs[i] != nil {
			t.Fatalf("store %d: %v", i, errs[i])
		}
		if !bytes.Equal(keys[i], keys[0]) {
			t.Fatalf("store %d got a different key", i)
		}
	}
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil || len(entries) != 1 {
		t.Fatalf("files left in the directory: %v, %v", entries, err)
	}
}
