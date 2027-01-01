package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const esphomeLegacyConfig = `{"cameras":{},"camera_order":[],"events":[]}`

func isolateESPHomeSetting(t *testing.T) {
	t.Helper()
	prevEnabled := esphomeEnabled.get()
	prevCeiling := recordingFilesystemCeiling.get()
	t.Cleanup(func() {
		esphomeEnabled.set(prevEnabled)
		recordingFilesystemCeiling.set(prevCeiling)
	})
	esphomeEnabled.set(false)
}

func esphomeTestNVR() *NVR {
	return &NVR{cameras: map[string]*Camera{}, cameraOrder: []string{}, events: []Event{}}
}

func esphomeConfigWith(value string) []byte {
	return []byte(`{"cameras":{},"camera_order":[],"events":[],"esphome_enabled":` + value + `}`)
}

func TestESPHomeOffIsNotWritten(t *testing.T) {
	isolateESPHomeSetting(t)
	path := filepath.Join(t.TempDir(), "cameras.json")
	if err := esphomeTestNVR().saveAt(path); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "esphome") {
		t.Fatalf("off setting was written: %s", raw)
	}
	if !strings.Contains(string(raw), "max_filesystem_used_percent") {
		t.Fatalf("ceiling missing: %s", raw)
	}
}

func TestESPHomeSettingRoundTrip(t *testing.T) {
	isolateESPHomeSetting(t)
	path := filepath.Join(t.TempDir(), "cameras.json")
	n := esphomeTestNVR()
	esphomeEnabled.set(true)
	if err := n.saveAt(path); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var saved struct {
		Enabled *bool `json:"esphome_enabled"`
		Ceiling *int  `json:"max_filesystem_used_percent"`
	}
	if err := json.Unmarshal(raw, &saved); err != nil {
		t.Fatal(err)
	}
	if saved.Enabled == nil || !*saved.Enabled || saved.Ceiling == nil || *saved.Ceiling != recordingFilesystemCeiling.get() {
		t.Fatalf("expected enabled ESPHome and current ceiling: %s", raw)
	}
	esphomeEnabled.set(false)
	if err := esphomeTestNVR().loadAt(path); err != nil {
		t.Fatal(err)
	}
	if !esphomeEnabled.get() {
		t.Fatal("enabled setting was not loaded")
	}
	esphomeEnabled.set(false)
	if err := n.saveAt(path); err != nil {
		t.Fatal(err)
	}
	raw, err = os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "esphome") {
		t.Fatalf("key not dropped after turning off: %s", raw)
	}
	esphomeEnabled.set(true)
	if err := esphomeTestNVR().loadAt(path); err != nil {
		t.Fatal(err)
	}
	if esphomeEnabled.get() {
		t.Fatal("missing key did not load as off")
	}
}

func TestESPHomeMissingKeyIsOff(t *testing.T) {
	isolateESPHomeSetting(t)
	if on, err := storedESPHomeEnabled([]byte(esphomeLegacyConfig)); err != nil || on {
		t.Fatalf("got %v, %v; want off, no error", on, err)
	}
	if _, err := decodeState([]byte(esphomeLegacyConfig)); err != nil {
		t.Fatalf("existing configuration refused: %v", err)
	}
}

func TestESPHomeInvalidValuesAreRefused(t *testing.T) {
	isolateESPHomeSetting(t)
	for _, value := range []string{`"true"`, `"yes"`, `1`, `0`, `null`, `""`, `{}`, `[]`, `True`} {
		raw := esphomeConfigWith(value)
		if _, err := decodeState(raw); err == nil {
			t.Errorf("value %s accepted by decodeState", value)
		}
	}
	for value, want := range map[string]bool{`true`: true, ` false `: false} {
		got, err := storedESPHomeEnabled(esphomeConfigWith(value))
		if err != nil || got != want {
			t.Errorf("value %q: got %v, %v; want %v", value, got, err, want)
		}
		if _, err := decodeState(esphomeConfigWith(value)); err != nil {
			t.Errorf("value %q refused by decodeState: %v", value, err)
		}
	}
}

func TestESPHomeInvalidValueLeavesSettingAlone(t *testing.T) {
	isolateESPHomeSetting(t)
	path := filepath.Join(t.TempDir(), "cameras.json")
	if err := os.WriteFile(path, esphomeConfigWith(`"yes"`), 0600); err != nil {
		t.Fatal(err)
	}
	esphomeEnabled.set(true)
	if err := esphomeTestNVR().loadAt(path); err == nil {
		t.Fatal("invalid configuration was loaded")
	}
	if !esphomeEnabled.get() {
		t.Fatal("failed load changed the setting")
	}
}

func TestESPHomeKeyDoesNotStopAnOlderReader(t *testing.T) {
	isolateESPHomeSetting(t)
	var older persistedState
	if err := json.Unmarshal(esphomeConfigWith(`true`), &older); err != nil {
		t.Fatalf("older reader failed on the new key: %v", err)
	}
	if _, err := storedFilesystemCeiling(esphomeConfigWith(`true`)); err != nil {
		t.Fatalf("ceiling reader failed on the new key: %v", err)
	}
}

func TestESPHomeSaveRefusesInvalidExistingConfiguration(t *testing.T) {
	isolateESPHomeSetting(t)
	path := filepath.Join(t.TempDir(), "cameras.json")
	bad := esphomeConfigWith(`"yes"`)
	if err := os.WriteFile(path, bad, 0600); err != nil {
		t.Fatal(err)
	}
	if err := esphomeTestNVR().saveAt(path); err == nil {
		t.Fatal("save overwrote an invalid configuration")
	}
	got, err := os.ReadFile(path)
	if err != nil || string(got) != string(bad) {
		t.Fatalf("configuration changed: %s, %v", got, err)
	}
}
