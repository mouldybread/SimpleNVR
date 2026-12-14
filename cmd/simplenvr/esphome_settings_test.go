package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"simplenvr/internal/esphome"
)

type settingsRunner struct {
	started   chan esphome.Config
	stopped   chan struct{}
	calls     atomic.Int32
	exitFirst bool
}

func (r *settingsRunner) run(ctx context.Context, cfg esphome.Config) error {
	r.started <- cfg
	if r.exitFirst && r.calls.Add(1) == 1 {
		return nil
	}
	<-ctx.Done()
	r.stopped <- struct{}{}
	return nil
}

type settingsFixture struct {
	t       *testing.T
	gate    *shutdownGate
	runner  *settingsRunner
	path    string
	saves   int
	saveErr error
}

func newSettingsFixture(t *testing.T) *settingsFixture {
	t.Helper()
	resetESPHomeControl(t)
	f := &settingsFixture{
		t:      t,
		gate:   newShutdownGate(http.NewServeMux()),
		runner: &settingsRunner{started: make(chan esphome.Config, 8), stopped: make(chan struct{}, 8)},
		path:   filepath.Join(t.TempDir(), "esphome.json"),
	}
	setESPHomeManager(&esphomeManager{gate: f.gate, identityPath: f.path, run: f.runner.run})
	oldSave := esphomeSave
	esphomeSave = func() error { f.saves++; return f.saveErr }
	t.Cleanup(func() {
		esphomeSave = oldSave
		f.gate.beginShutdown()
	})
	return f
}

func (f *settingsFixture) postType(body, contentType string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, esphomeSettingsPath, strings.NewReader(body))
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	rec := httptest.NewRecorder()
	esphomeSettingsHandler(rec, req)
	return rec
}

func (f *settingsFixture) post(body string) *httptest.ResponseRecorder {
	return f.postType(body, "application/json")
}

func (f *settingsFixture) expectStarted() esphome.Config {
	f.t.Helper()
	select {
	case cfg := <-f.runner.started:
		return cfg
	case <-time.After(3 * time.Second):
		f.t.Fatal("the server was not started")
	}
	return esphome.Config{}
}

func (f *settingsFixture) expectNoStart() {
	f.t.Helper()
	select {
	case <-f.runner.started:
		f.t.Fatal("the server was started")
	case <-time.After(100 * time.Millisecond):
	}
}

func (f *settingsFixture) expectStopped() {
	f.t.Helper()
	select {
	case <-f.runner.stopped:
	case <-time.After(3 * time.Second):
		f.t.Fatal("the server was not stopped")
	}
}

func (f *settingsFixture) expectNotStopped() {
	f.t.Helper()
	select {
	case <-f.runner.stopped:
		f.t.Fatal("the server was stopped")
	case <-time.After(100 * time.Millisecond):
	}
}

func decodeStatus(t *testing.T, rec *httptest.ResponseRecorder) esphomeStatus {
	t.Helper()
	var st esphomeStatus
	if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil {
		t.Fatalf("body %q: %v", rec.Body, err)
	}
	return st
}

func TestESPHomeSettingsRoutePolicy(t *testing.T) {
	if esphomeSettingsPath != "/api/esphome/settings" {
		t.Fatalf("route constant changed: %s", esphomeSettingsPath)
	}
	if !mutationPaths[esphomeSettingsPath] {
		t.Error("the shutdown gate would not wait for a setting being saved")
	}
	if _, ok := methodPolicy(esphomeSettingsPath, http.MethodPost); !ok {
		t.Error("auth layer refuses POST")
	}
	for _, m := range []string{http.MethodGet, http.MethodHead, http.MethodPut, http.MethodDelete} {
		if _, ok := methodPolicy(esphomeSettingsPath, m); ok {
			t.Errorf("auth layer accepts %s", m)
		}
	}
}

func TestESPHomeTurningOnStartsTheServerAndSaves(t *testing.T) {
	f := newSettingsFixture(t)
	rec := f.post(`{"enabled":true}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
		t.Errorf("Cache-Control = %q", cc)
	}
	if st := decodeStatus(t, rec); !st.Enabled || st.Name == "" {
		t.Fatalf("status = %+v", st)
	}
	cfg := f.expectStarted()
	if cfg.KeySource == nil || cfg.AllowPlaintext {
		t.Fatalf("config = %+v", cfg)
	}
	if f.saves != 1 || !esphomeEnabled.get() {
		t.Fatalf("saves = %d, enabled = %v", f.saves, esphomeEnabled.get())
	}
	if r := call(esphomeKeyHandler, http.MethodGet, esphomeKeyPath); r.Code != http.StatusOK {
		t.Fatalf("the key route after turning on: %d", r.Code)
	}
}

func TestESPHomeTurningOnTwiceStartsOneServer(t *testing.T) {
	f := newSettingsFixture(t)
	if rec := f.post(`{"enabled":true}`); rec.Code != http.StatusOK {
		t.Fatalf("first: %d", rec.Code)
	}
	f.expectStarted()
	if rec := f.post(`{"enabled":true}`); rec.Code != http.StatusOK {
		t.Fatalf("second: %d", rec.Code)
	}
	f.expectNoStart()
}

func TestESPHomeTurningOffStopsTheServerBeforeAnswering(t *testing.T) {
	f := newSettingsFixture(t)
	f.post(`{"enabled":true}`)
	f.expectStarted()
	rec := f.post(`{"enabled":false}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	select {
	case <-f.runner.stopped:
	default:
		t.Fatal("the answer came before the server stopped")
	}
	if st := decodeStatus(t, rec); st.Enabled || st.Running {
		t.Fatalf("status = %+v", st)
	}
	if esphomeEnabled.get() || f.saves != 2 {
		t.Fatalf("enabled = %v, saves = %d", esphomeEnabled.get(), f.saves)
	}
	if keys, _, _ := esphomeCtl.snapshot(); keys != nil {
		t.Fatal("the key routes still work while off")
	}
	if r := call(esphomeKeyHandler, http.MethodGet, esphomeKeyPath); r.Code != http.StatusServiceUnavailable {
		t.Fatalf("the key route while off: %d", r.Code)
	}
}

func TestESPHomeServerThatEndedOnItsOwnIsStartedAgain(t *testing.T) {
	f := newSettingsFixture(t)
	f.runner.exitFirst = true
	f.post(`{"enabled":true}`)
	f.expectStarted()
	deadline := time.Now().Add(3 * time.Second)
	for {
		f.post(`{"enabled":true}`)
		select {
		case <-f.runner.started:
			return
		case <-time.After(50 * time.Millisecond):
		}
		if time.Now().After(deadline) {
			t.Fatal("the server was not started again")
		}
	}
}

func TestESPHomeFailedSaveWhenTurningOnStopsTheServer(t *testing.T) {
	f := newSettingsFixture(t)
	f.saveErr = errors.New("disk is full at /recordings")
	rec := f.post(`{"enabled":true}`)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status %d", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "disk") || strings.Contains(rec.Body.String(), "/recordings") {
		t.Fatalf("the answer leaks the cause: %q", rec.Body)
	}
	f.expectStarted()
	f.expectStopped()
	if esphomeEnabled.get() {
		t.Fatal("the setting stayed on although it was not saved")
	}
	if keys, _, _ := esphomeCtl.snapshot(); keys != nil {
		t.Fatal("the key routes still work")
	}
}

func TestESPHomeFailedSaveWhenTurningOffKeepsItRunning(t *testing.T) {
	f := newSettingsFixture(t)
	f.post(`{"enabled":true}`)
	f.expectStarted()
	f.saveErr = errors.New("disk")
	rec := f.post(`{"enabled":false}`)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status %d", rec.Code)
	}
	f.expectNotStopped()
	if !esphomeEnabled.get() {
		t.Fatal("the setting changed although it was not saved")
	}
	if keys, _, _ := esphomeCtl.snapshot(); keys == nil {
		t.Fatal("the key routes stopped working")
	}
}

func TestESPHomeStartFailureIsReportedAndNothingIsSaved(t *testing.T) {
	f := newSettingsFixture(t)
	keyPath := esphomeKeyFile(f.path)
	if err := os.WriteFile(keyPath, []byte("AQIDBAUGBwgJCgsMDQ4PEBESExQVFhcYGRobHB0eHyA=\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(keyPath, 0o644); err != nil {
		t.Fatal(err)
	}
	rec := f.post(`{"enabled":true}`)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status %d", rec.Code)
	}
	if strings.Contains(rec.Body.String(), keyPath) {
		t.Fatalf("the answer shows a path: %q", rec.Body)
	}
	if f.saves != 0 || esphomeEnabled.get() {
		t.Fatalf("saves = %d, enabled = %v", f.saves, esphomeEnabled.get())
	}
	f.expectNoStart()
}

func TestESPHomeSettingsRefusesBadRequests(t *testing.T) {
	f := newSettingsFixture(t)
	for name, body := range map[string]string{
		"empty":           ``,
		"empty object":    `{}`,
		"null":            `{"enabled":null}`,
		"string":          `{"enabled":"true"}`,
		"number":          `{"enabled":1}`,
		"unknown field":   `{"enabled":true,"x":1}`,
		"trailing data":   `{"enabled":true} {}`,
		"array":           `[true]`,
		"too large":       `{"enabled":true,"pad":"` + strings.Repeat("a", 2000) + `"}`,
	} {
		if rec := f.post(body); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: status %d, want 400", name, rec.Code)
		}
	}
	if rec := f.postType(`{"enabled":true}`, "text/plain"); rec.Code != http.StatusUnsupportedMediaType {
		t.Errorf("text/plain: status %d, want 415", rec.Code)
	}
	if rec := f.postType(`{"enabled":true}`, ""); rec.Code != http.StatusUnsupportedMediaType {
		t.Errorf("no content type: status %d, want 415", rec.Code)
	}
	if rec := call(esphomeSettingsHandler, http.MethodGet, esphomeSettingsPath); rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("GET: status %d, want 405", rec.Code)
	}
	if f.saves != 0 || esphomeEnabled.get() {
		t.Fatalf("a bad request changed something: saves = %d", f.saves)
	}
	f.expectNoStart()
}

func TestESPHomeCannotBeTurnedOnDuringShutdown(t *testing.T) {
	f := newSettingsFixture(t)
	f.gate.beginShutdown()
	rec := f.post(`{"enabled":true}`)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status %d", rec.Code)
	}
	if f.saves != 0 || esphomeEnabled.get() {
		t.Fatalf("saves = %d, enabled = %v", f.saves, esphomeEnabled.get())
	}
	f.expectNoStart()
}

func TestESPHomeSettingsWithoutAManager(t *testing.T) {
	resetESPHomeControl(t)
	req := httptest.NewRequest(http.MethodPost, esphomeSettingsPath, strings.NewReader(`{"enabled":true}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	esphomeSettingsHandler(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status %d", rec.Code)
	}
}
