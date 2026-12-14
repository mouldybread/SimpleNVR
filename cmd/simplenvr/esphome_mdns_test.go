package main

import (
	"net/http"
	"path/filepath"
	"testing"
	"time"
)

func TestESPHomeAnnouncesOverMDNSByDefault(t *testing.T) {
	resetESPHomeControl(t)
	t.Setenv(esphomeDisableMDNSEnv, "")
	gate := newShutdownGate(http.NewServeMux())
	run, called := esphomeTestRunner()
	path := filepath.Join(t.TempDir(), "esphome.json")
	if !startESPHome(gate, true, false, path, run) {
		t.Fatal("not started")
	}
	select {
	case cfg := <-called:
		if cfg.Advertise == nil {
			t.Fatal("the device would not announce itself")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("server was not run")
	}
}

func TestESPHomeMDNSCanBeTurnedOff(t *testing.T) {
	resetESPHomeControl(t)
	t.Setenv(esphomeDisableMDNSEnv, "1")
	gate := newShutdownGate(http.NewServeMux())
	run, called := esphomeTestRunner()
	path := filepath.Join(t.TempDir(), "esphome.json")
	if !startESPHome(gate, true, false, path, run) {
		t.Fatal("not started")
	}
	select {
	case cfg := <-called:
		if cfg.Advertise != nil {
			t.Fatal("the device announces itself although that was turned off")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("server was not run")
	}
}

func TestESPHomeMDNSOnlyOffForTheValueOne(t *testing.T) {
	for _, v := range []string{"0", "true", "yes", ""} {
		t.Setenv(esphomeDisableMDNSEnv, v)
		if esphomeAdvertiser() == nil {
			t.Errorf("%q turned mDNS off", v)
		}
	}
}
