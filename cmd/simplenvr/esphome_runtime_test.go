package main

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"simplenvr/internal/esphome"
	"simplenvr/internal/esphome/noise"
)

func esphomeTestRunner() (func(context.Context, esphome.Config) error, chan esphome.Config) {
	called := make(chan esphome.Config, 1)
	return func(_ context.Context, cfg esphome.Config) error {
		called <- cfg
		return nil
	}, called
}

func expectNoRun(t *testing.T, called chan esphome.Config, why string) {
	t.Helper()
	select {
	case <-called:
		t.Fatalf("server ran %s", why)
	case <-time.After(50 * time.Millisecond):
	}
}

func TestESPHomeFilesAreBesideTheLoginFile(t *testing.T) {
	if got := esphomeIdentityFile("/recordings/.auth/credentials.json"); got != "/recordings/.auth/esphome.json" {
		t.Fatalf("identity file: %s", got)
	}
	if got := esphomeKeyFile("/recordings/.auth/credentials.json"); got != "/recordings/.auth/esphome.key" {
		t.Fatalf("key file: %s", got)
	}
	if got := esphomeKeyFile("/recordings/.auth/esphome.json"); got != "/recordings/.auth/esphome.key" {
		t.Fatalf("key file from the identity file: %s", got)
	}
}

func TestESPHomeNotStartedWhenOff(t *testing.T) {
	resetESPHomeControl(t)
	gate := newShutdownGate(http.NewServeMux())
	run, called := esphomeTestRunner()
	path := filepath.Join(t.TempDir(), "esphome.json")
	if startESPHome(gate, false, true, path, run) {
		t.Fatal("started while off")
	}
	for _, p := range []string{path, esphomeKeyFile(path)} {
		if _, err := os.Lstat(p); err == nil {
			t.Fatalf("%s made while off", p)
		}
	}
	if keys, _, _ := esphomeCtl.snapshot(); keys != nil {
		t.Fatal("the key routes would work while off")
	}
	expectNoRun(t, called, "while off")
}

func TestESPHomeStartsEncryptedByDefault(t *testing.T) {
	resetESPHomeControl(t)
	gate := newShutdownGate(http.NewServeMux())
	run, called := esphomeTestRunner()
	path := filepath.Join(t.TempDir(), "sub", "esphome.json")
	if !startESPHome(gate, true, false, path, run) {
		t.Fatal("not started")
	}
	select {
	case cfg := <-called:
		if cfg.AllowPlaintext {
			t.Fatal("plaintext is allowed by default")
		}
		if cfg.KeySource == nil || cfg.Identity.Name == "" || cfg.Identity.MAC == "" {
			t.Fatalf("config = %+v", cfg)
		}
		key, err := cfg.KeySource()
		if err != nil || len(key) != noise.KeySize {
			t.Fatalf("key source: %d bytes, %v", len(key), err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("server was not run")
	}
	for _, p := range []string{path, esphomeKeyFile(path)} {
		fi, err := os.Lstat(p)
		if err != nil {
			t.Fatal(err)
		}
		if fi.Mode().Perm()&0o077 != 0 {
			t.Fatalf("%s has mode %v", p, fi.Mode())
		}
	}
	if keys, name, _ := esphomeCtl.snapshot(); keys == nil || name == "" {
		t.Fatal("the key routes were not set up")
	}
}

func TestESPHomePlaintextIsOnlyAddedOnRequest(t *testing.T) {
	resetESPHomeControl(t)
	gate := newShutdownGate(http.NewServeMux())
	run, called := esphomeTestRunner()
	path := filepath.Join(t.TempDir(), "esphome.json")
	if !startESPHome(gate, true, true, path, run) {
		t.Fatal("not started")
	}
	select {
	case cfg := <-called:
		if !cfg.AllowPlaintext || cfg.KeySource == nil {
			t.Fatalf("plaintext must be added to encryption, not replace it: %+v", cfg)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("server was not run")
	}
}

func TestESPHomeKeepsTheSameKeyAcrossStarts(t *testing.T) {
	resetESPHomeControl(t)
	path := filepath.Join(t.TempDir(), "esphome.json")
	var keys [][]byte
	for i := 0; i < 2; i++ {
		gate := newShutdownGate(http.NewServeMux())
		run, called := esphomeTestRunner()
		if !startESPHome(gate, true, false, path, run) {
			t.Fatalf("start %d: not started", i)
		}
		cfg := <-called
		k, err := cfg.KeySource()
		if err != nil {
			t.Fatal(err)
		}
		keys = append(keys, k)
	}
	if string(keys[0]) != string(keys[1]) {
		t.Fatal("the key changed between starts")
	}
}

func TestESPHomeNotStartedWithUnsafeIdentityFile(t *testing.T) {
	resetESPHomeControl(t)
	gate := newShutdownGate(http.NewServeMux())
	run, called := esphomeTestRunner()
	path := filepath.Join(t.TempDir(), "esphome.json")
	if err := os.WriteFile(path, []byte(`{"name":"simplenvr-0a1b","mac":"02:AB:CD:EF:01:23"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	if startESPHome(gate, true, true, path, run) {
		t.Fatal("started with an unsafe identity file")
	}
	expectNoRun(t, called, "with an unsafe identity file")
}

func TestESPHomeNotStartedWithUnsafeOrInvalidKeyFile(t *testing.T) {
	for name, setup := range map[string]func(t *testing.T, keyPath string){
		"readable by others": func(t *testing.T, keyPath string) {
			if err := os.WriteFile(keyPath, []byte("AQIDBAUGBwgJCgsMDQ4PEBESExQVFhcYGRobHB0eHyA=\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(keyPath, 0o644); err != nil {
				t.Fatal(err)
			}
		},
		"not a key": func(t *testing.T, keyPath string) {
			if err := os.WriteFile(keyPath, []byte("not a key\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			resetESPHomeControl(t)
			gate := newShutdownGate(http.NewServeMux())
			run, called := esphomeTestRunner()
			path := filepath.Join(t.TempDir(), "esphome.json")
			setup(t, esphomeKeyFile(path))
			if startESPHome(gate, true, false, path, run) {
				t.Fatal("started with a bad key file")
			}
			expectNoRun(t, called, "with a bad key file")
		})
	}
}

func TestESPHomeNotStartedAfterShutdownBegins(t *testing.T) {
	resetESPHomeControl(t)
	gate := newShutdownGate(http.NewServeMux())
	gate.beginShutdown()
	run, called := esphomeTestRunner()
	path := filepath.Join(t.TempDir(), "esphome.json")
	if startESPHome(gate, true, true, path, run) {
		t.Fatal("started after shutdown began")
	}
	expectNoRun(t, called, "after shutdown began")
}
