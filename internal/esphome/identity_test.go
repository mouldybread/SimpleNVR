package esphome

import (
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestNewIdentity(t *testing.T) {
	seen := map[string]bool{}
	for i := 0; i < 50; i++ {
		id, err := NewIdentity()
		if err != nil {
			t.Fatal(err)
		}
		if err := id.validate(); err != nil {
			t.Fatalf("%+v: %v", id, err)
		}
		if !strings.HasPrefix(id.Name, "simplenvr-") || len(id.Name) != len("simplenvr-")+4 {
			t.Fatalf("name %q", id.Name)
		}
		hw, err := net.ParseMAC(id.MAC)
		if err != nil {
			t.Fatal(err)
		}
		if hw[0]&0x02 == 0 || hw[0]&0x01 != 0 {
			t.Fatalf("MAC %s is not locally administered unicast", id.MAC)
		}
		seen[id.MAC] = true
	}
	if len(seen) < 45 {
		t.Fatalf("MAC addresses repeat: %d distinct of 50", len(seen))
	}
}

func TestLoadOrCreateIdentityCreatesOnceAndReloads(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a", "b", "esphome.json")
	first, err := LoadOrCreateIdentity(path)
	if err != nil {
		t.Fatal(err)
	}
	fi, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm()&0o077 != 0 {
		t.Fatalf("file mode %v", fi.Mode())
	}
	second, err := LoadOrCreateIdentity(path)
	if err != nil || second != first {
		t.Fatalf("reload = %+v, %v; want %+v", second, err, first)
	}
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil || len(entries) != 1 {
		t.Fatalf("directory holds %d entries, %v", len(entries), err)
	}
}

func TestLoadOrCreateIdentityRefusesUnsafeFiles(t *testing.T) {
	dir := t.TempDir()
	write := func(name, content string, mode os.FileMode) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(content), mode); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(p, mode); err != nil {
			t.Fatal(err)
		}
		return p
	}
	good := `{"name":"simplenvr-0a1b","mac":"02:AB:CD:EF:01:23"}`

	groupReadable := write("group.json", good, 0o640)
	if _, err := LoadOrCreateIdentity(groupReadable); !errors.Is(err, ErrUnsafeIdentityFile) {
		t.Errorf("group readable: got %v", err)
	}

	target := write("target.json", good, 0o600)
	link := filepath.Join(dir, "link.json")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadOrCreateIdentity(link); !errors.Is(err, ErrUnsafeIdentityFile) {
		t.Errorf("symlink: got %v", err)
	}

	dangling := filepath.Join(dir, "dangling.json")
	if err := os.Symlink(filepath.Join(dir, "missing.json"), dangling); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadOrCreateIdentity(dangling); !errors.Is(err, ErrUnsafeIdentityFile) {
		t.Errorf("dangling symlink: got %v", err)
	}
	if _, err := os.Lstat(filepath.Join(dir, "missing.json")); err == nil {
		t.Error("a file was created behind a dangling symlink")
	}

	asDir := filepath.Join(dir, "isdir.json")
	if err := os.Mkdir(asDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadOrCreateIdentity(asDir); !errors.Is(err, ErrUnsafeIdentityFile) {
		t.Errorf("directory: got %v", err)
	}

	big := write("big.json", strings.Repeat(" ", maxIdentityFileSize+1), 0o600)
	if _, err := LoadOrCreateIdentity(big); !errors.Is(err, ErrUnsafeIdentityFile) {
		t.Errorf("large file: got %v", err)
	}
}

func TestLoadOrCreateIdentityRefusesInvalidContent(t *testing.T) {
	dir := t.TempDir()
	for name, content := range map[string]string{
		"broken":     `{`,
		"empty":      `{}`,
		"badname":    `{"name":"Simple NVR","mac":"02:AB:CD:EF:01:23"}`,
		"longname":   `{"name":"simplenvr-aaaaaaaaaaaaaaaaaaaaaaaaaaaa","mac":"02:AB:CD:EF:01:23"}`,
		"badmac":     `{"name":"simplenvr-0a1b","mac":"02-AB-CD-EF-01-23"}`,
		"shortmac":   `{"name":"simplenvr-0a1b","mac":"02:AB:CD"}`,
		"eightbytes": `{"name":"simplenvr-0a1b","mac":"02:AB:CD:EF:01:23:45:67"}`,
	} {
		p := filepath.Join(dir, name+".json")
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadOrCreateIdentity(p); err == nil {
			t.Errorf("%s: accepted", name)
		}
		got, err := os.ReadFile(p)
		if err != nil || string(got) != content {
			t.Errorf("%s: file was changed", name)
		}
	}
}

func TestLoadOrCreateIdentityConcurrent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "esphome.json")
	const workers = 8
	results := make([]Identity, workers)
	errs := make([]error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			results[i], errs[i] = LoadOrCreateIdentity(path)
		}(i)
	}
	wg.Wait()
	for i := 0; i < workers; i++ {
		if errs[i] != nil {
			t.Fatalf("worker %d: %v", i, errs[i])
		}
		if results[i] != results[0] {
			t.Fatalf("worker %d got %+v, worker 0 got %+v", i, results[i], results[0])
		}
	}
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil || len(entries) != 1 {
		t.Fatalf("directory holds %d entries, %v", len(entries), err)
	}
}
