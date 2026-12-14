package main

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"simplenvr/internal/esphome"
)

func esphomeTestRunner() (func(context.Context, esphome.Config) error, chan esphome.Config) {
	called := make(chan esphome.Config, 1)
	return func(_ context.Context, cfg esphome.Config) error {
		called <- cfg
		return nil
	}, called
}

func TestESPHomeIdentityFileIsBesideTheLoginFile(t *testing.T) {
	got := esphomeIdentityFile("/recordings/.auth/credentials.json")
	if got != "/recordings/.auth/esphome.json" {
		t.Fatalf("got %s", got)
	}
}

func TestESPHomeNotStartedWhenOff(t *testing.T) {
	gate := newShutdownGate(http.NewServeMux())
	run, called := esphomeTestRunner()
	path := filepath.Join(t.TempDir(), "esphome.json")
	if startESPHome(gate, false, true, path, run) {
		t.Fatal("started while off")
	}
	if _, err := os.Lstat(path); err == nil {
		t.Fatal("identity file made while off")
	}
	select {
	case <-called:
		t.Fatal("server ran while off")
	case <-time.After(50 * time.Millisecond):
	}
}

func TestESPHomeNotStartedWithoutPlaintextPermission(t *testing.T) {
	gate := newShutdownGate(http.NewServeMux())
	run, called := esphomeTestRunner()
	path := filepath.Join(t.TempDir(), "esphome.json")
	if startESPHome(gate, true, false, path, run) {
		t.Fatal("started without permission for plaintext")
	}
	if _, err := os.Lstat(path); err == nil {
		t.Fatal("identity file made without permission for plaintext")
	}
	select {
	case <-called:
		t.Fatal("server ran without permission for plaintext")
	case <-time.After(50 * time.Millisecond):
	}
}

func TestESPHomeNotStartedWithUnsafeIdentityFile(t *testing.T) {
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
	select {
	case <-called:
		t.Fatal("server ran with an unsafe identity file")
	case <-time.After(50 * time.Millisecond):
	}
}

func TestESPHomeStartsWhenOnAndAllowed(t *testing.T) {
	gate := newShutdownGate(http.NewServeMux())
	run, called := esphomeTestRunner()
	path := filepath.Join(t.TempDir(), "sub", "esphome.json")
	if !startESPHome(gate, true, true, path, run) {
		t.Fatal("not started")
	}
	select {
	case cfg := <-called:
		if !cfg.AllowPlaintext || cfg.Identity.Name == "" || cfg.Identity.MAC == "" {
			t.Fatalf("config = %+v", cfg)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("server was not run")
	}
	fi, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm()&0o077 != 0 {
		t.Fatalf("identity file mode %v", fi.Mode())
	}
}

func TestESPHomeNotStartedAfterShutdownBegins(t *testing.T) {
	gate := newShutdownGate(http.NewServeMux())
	gate.beginShutdown()
	run, called := esphomeTestRunner()
	path := filepath.Join(t.TempDir(), "esphome.json")
	if startESPHome(gate, true, true, path, run) {
		t.Fatal("started after shutdown began")
	}
	select {
	case <-called:
		t.Fatal("server ran after shutdown began")
	case <-time.After(50 * time.Millisecond):
	}
}
