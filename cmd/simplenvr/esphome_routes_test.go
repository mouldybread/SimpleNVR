package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"simplenvr/internal/esphome"
)

// resetESPHomeControl clears what the manager set up, so tests do not see each
// other's state.
func resetESPHomeControl(t *testing.T) {
	t.Helper()
	reset := func() {
		esphomeCtl.configure(nil, "")
		esphomeCtl.setServer(nil)
		setESPHomeManager(nil)
		esphomeEnabled.set(false)
	}
	reset()
	t.Cleanup(reset)
}

func configuredKeyStore(t *testing.T) (*esphome.KeyStore, string) {
	t.Helper()
	resetESPHomeControl(t)
	path := filepath.Join(t.TempDir(), "esphome.key")
	ks := esphome.NewKeyStore(path)
	esphomeCtl.configure(ks, "simplenvr-0a1b")
	return ks, path
}

func call(h http.HandlerFunc, method, target string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h(rec, httptest.NewRequest(method, target, nil))
	return rec
}

func TestESPHomeRoutesMethodsAndTracking(t *testing.T) {
	if esphomeStatusPath != "/api/esphome/status" || esphomeKeyPath != "/api/esphome/key" || esphomeRegenerateKeyPath != "/api/esphome/regenerate-key" {
		t.Fatal("a route constant changed")
	}
	for _, p := range []string{esphomeStatusPath, esphomeKeyPath} {
		if mutationPaths[p] {
			t.Errorf("%s is a mutation path", p)
		}
		for _, m := range []string{http.MethodGet, http.MethodHead} {
			if _, ok := methodPolicy(p, m); !ok {
				t.Errorf("auth layer refuses %s on %s", m, p)
			}
		}
		if _, ok := methodPolicy(p, http.MethodPost); ok {
			t.Errorf("auth layer accepts POST on %s", p)
		}
	}
	if !mutationPaths[esphomeRegenerateKeyPath] {
		t.Error("the shutdown gate would not wait for a key being replaced")
	}
	if _, ok := methodPolicy(esphomeRegenerateKeyPath, http.MethodPost); !ok {
		t.Error("auth layer refuses POST on the regenerate route")
	}
	for _, m := range []string{http.MethodGet, http.MethodPut, http.MethodDelete} {
		if _, ok := methodPolicy(esphomeRegenerateKeyPath, m); ok {
			t.Errorf("auth layer accepts %s on the regenerate route", m)
		}
	}
}

func TestESPHomeKeyRouteWhileOffMakesNoFile(t *testing.T) {
	resetESPHomeControl(t)
	for name, rec := range map[string]*httptest.ResponseRecorder{
		"key":        call(esphomeKeyHandler, http.MethodGet, esphomeKeyPath),
		"regenerate": call(esphomeRegenerateKeyHandler, http.MethodPost, esphomeRegenerateKeyPath),
	} {
		if rec.Code != http.StatusServiceUnavailable {
			t.Errorf("%s: status %d, want 503", name, rec.Code)
		}
	}
}

func TestESPHomeKeyRouteReturnsTheKey(t *testing.T) {
	ks, path := configuredKeyStore(t)
	rec := call(esphomeKeyHandler, http.MethodGet, esphomeKeyPath)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
		t.Errorf("Cache-Control = %q", cc)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Errorf("Content-Type = %q", ct)
	}
	var body struct {
		Key string `json:"key"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || len(body.Key) != 44 {
		t.Fatalf("body %q: %v", rec.Body, err)
	}
	if want, err := ks.Text(); err != nil || body.Key != want {
		t.Fatalf("route gave %q, store has %q, %v", body.Key, want, err)
	}
	if _, err := os.Lstat(path); err != nil {
		t.Fatalf("no key file: %v", err)
	}
	if again := call(esphomeKeyHandler, http.MethodGet, esphomeKeyPath); again.Body.String() != rec.Body.String() {
		t.Error("the key changed between two reads")
	}
	for _, m := range []string{http.MethodPost, http.MethodPut, http.MethodDelete} {
		if r := call(esphomeKeyHandler, m, esphomeKeyPath); r.Code != http.StatusMethodNotAllowed || r.Header().Get("Allow") == "" {
			t.Errorf("%s: status %d", m, r.Code)
		}
	}
}

func TestESPHomeKeyRouteFailureDoesNotLeak(t *testing.T) {
	_, path := configuredKeyStore(t)
	if err := os.WriteFile(path, []byte("SECRETSECRETSECRETSECRETSECRET\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	rec := call(esphomeKeyHandler, http.MethodGet, esphomeKeyPath)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status %d", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "SECRET") || strings.Contains(rec.Body.String(), path) {
		t.Fatalf("the answer leaks: %q", rec.Body)
	}
}

func TestESPHomeRegenerateReplacesTheKeyAndReportsDisconnects(t *testing.T) {
	ks, _ := configuredKeyStore(t)
	id, err := esphome.NewIdentity()
	if err != nil {
		t.Fatal(err)
	}
	esphomeCtl.setServer(esphome.New(esphome.Config{Identity: id, AllowPlaintext: true}))
	old, err := ks.Text()
	if err != nil {
		t.Fatal(err)
	}
	rec := call(esphomeRegenerateKeyHandler, http.MethodPost, esphomeRegenerateKeyPath)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
		t.Errorf("Cache-Control = %q", cc)
	}
	var body struct {
		Success      bool   `json:"success"`
		Key          string `json:"key"`
		Disconnected int    `json:"disconnected"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if !body.Success || body.Key == "" || body.Key == old || body.Disconnected != 0 {
		t.Fatalf("body = %+v (old key %q)", body, old)
	}
	if now, err := ks.Text(); err != nil || now != body.Key {
		t.Fatalf("the stored key is %q, %v; the route said %q", now, err, body.Key)
	}
	if r := call(esphomeRegenerateKeyHandler, http.MethodGet, esphomeRegenerateKeyPath); r.Code != http.StatusMethodNotAllowed {
		t.Errorf("GET: status %d", r.Code)
	}
}

func TestESPHomeStatusNeverContainsTheKey(t *testing.T) {
	ks, _ := configuredKeyStore(t)
	esphomeEnabled.set(true)
	key, err := ks.Text()
	if err != nil {
		t.Fatal(err)
	}
	rec := call(esphomeStatusHandler, http.MethodGet, esphomeStatusPath)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d", rec.Code)
	}
	if strings.Contains(rec.Body.String(), key) || strings.Contains(strings.ToLower(rec.Body.String()), "key") {
		t.Fatalf("the status mentions the key: %s", rec.Body)
	}
	var st esphomeStatus
	if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	if !st.Enabled || st.Running || st.Name != "simplenvr-0a1b" || st.Clients != 0 || st.Discovery != "" {
		t.Fatalf("status = %+v", st)
	}
}

func TestESPHomeStatusWhileOff(t *testing.T) {
	resetESPHomeControl(t)
	rec := call(esphomeStatusHandler, http.MethodGet, esphomeStatusPath)
	var st esphomeStatus
	if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil || rec.Code != http.StatusOK || st.Enabled || st.Running {
		t.Fatalf("status %d, %+v, %v", rec.Code, st, err)
	}
}
