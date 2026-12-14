package main

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"mime"
	"net"
	"net/http"
	"sync"
)

// The routes sit behind the session check, like every other /api route, so they need
// a signed-in browser session. The auth layer already sends Cache-Control: no-store
// and refuses a cross-origin POST.
//
//	GET  /api/esphome/status          on or off, name, port, connections, discovery; never the key
//	POST /api/esphome/settings        {"enabled": true|false}: turn the feature on or off now
//	GET  /api/esphome/key             the key Home Assistant asks for
//	POST /api/esphome/regenerate-key  a new key; every client is disconnected
//
// While the feature is off the key routes answer 503 and make no file.
const (
	esphomeStatusPath        = "/api/esphome/status"
	esphomeSettingsPath      = "/api/esphome/settings"
	esphomeKeyPath           = "/api/esphome/key"
	esphomeRegenerateKeyPath = "/api/esphome/regenerate-key"
)

func init() {
	// A POST route is a tracked mutation, so the shutdown gate waits for a setting or a
	// key being saved. The two GET routes need no entry: paths outside mutationPaths
	// accept GET and HEAD.
	mutationPaths[esphomeSettingsPath] = true
	mutationPaths[esphomeRegenerateKeyPath] = true
	http.HandleFunc(esphomeStatusPath, esphomeStatusHandler)
	http.HandleFunc(esphomeSettingsPath, esphomeSettingsHandler)
	http.HandleFunc(esphomeKeyPath, esphomeKeyHandler)
	http.HandleFunc(esphomeRegenerateKeyPath, esphomeRegenerateKeyHandler)
}

// esphomeSave persists the settings. Tests replace it.
var esphomeSave = func() error { return nvr.save() }

// esphomeSettingMu makes one change of the setting at a time, so a failed save puts
// back the value that was current before that change.
var esphomeSettingMu sync.Mutex

func writeESPHomeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	json.NewEncoder(w).Encode(v)
}

func esphomeNotOn(w http.ResponseWriter) {
	http.Error(w, "ESPHome is not turned on", http.StatusServiceUnavailable)
}

type esphomeStatus struct {
	Enabled   bool   `json:"enabled"`
	Running   bool   `json:"running"`
	Name      string `json:"name,omitempty"`
	Port      int    `json:"port,omitempty"`
	Clients   int    `json:"clients"`
	Discovery string `json:"discovery,omitempty"` // off, starting, announcing or failed; only while running
}

// esphomeStatusNow never contains the key. running is whether the server has its port
// open now; enabled with running false means the server could not start or is
// waiting to open its port.
func esphomeStatusNow() esphomeStatus {
	_, name, srv := esphomeCtl.snapshot()
	st := esphomeStatus{Enabled: esphomeEnabled.get(), Name: name}
	if srv != nil && srv.Listening() {
		st.Running = true
		st.Clients = srv.Connections()
		st.Discovery = srv.Discovery()
		if a, ok := srv.Addr().(*net.TCPAddr); ok {
			st.Port = a.Port
		}
	}
	return st
}

func esphomeStatusHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	writeESPHomeJSON(w, esphomeStatusNow())
}

// applyESPHomeEnabled changes the setting and the running server together. It
// returns an HTTP status and message for a failure, or 0.
//
// Turning on starts the server first, so a bad key file is reported and the setting
// is not saved as on; if the save then fails the server is stopped again. Turning off
// saves first, so a failed save leaves the server running and the setting on, and
// stops the server only after the setting is safe on disk.
func applyESPHomeEnabled(m *esphomeManager, want bool, save func() error) (int, string) {
	previous := esphomeEnabled.get()
	if want {
		if err := m.start(); err != nil {
			log.Printf("ESPHome API could not be started: %v", err)
			if errors.Is(err, errESPHomeShuttingDown) {
				return http.StatusServiceUnavailable, "Server shutting down"
			}
			return http.StatusInternalServerError, "Unable to start the ESPHome API; see the log"
		}
		esphomeEnabled.set(true)
		if err := save(); err != nil {
			esphomeEnabled.set(previous)
			if !previous {
				m.stop()
			}
			log.Printf("Saving the ESPHome setting failed: %v", err)
			return http.StatusInternalServerError, "Failed to save the ESPHome setting"
		}
		return 0, ""
	}
	esphomeEnabled.set(false)
	if err := save(); err != nil {
		esphomeEnabled.set(previous)
		log.Printf("Saving the ESPHome setting failed: %v", err)
		return http.StatusInternalServerError, "Failed to save the ESPHome setting"
	}
	m.stop()
	return 0, ""
}

func esphomeSettingsHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mediaType != "application/json" {
		http.Error(w, "Content-Type must be application/json", http.StatusUnsupportedMediaType)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1024)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	var req struct {
		Enabled *bool `json:"enabled"`
	}
	if err := dec.Decode(&req); err != nil || req.Enabled == nil {
		http.Error(w, "enabled must be true or false", http.StatusBadRequest)
		return
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		http.Error(w, "enabled must be true or false", http.StatusBadRequest)
		return
	}
	m := currentESPHomeManager()
	if m == nil {
		http.Error(w, "ESPHome is not available", http.StatusServiceUnavailable)
		return
	}
	esphomeSettingMu.Lock()
	defer esphomeSettingMu.Unlock()
	if code, msg := applyESPHomeEnabled(m, *req.Enabled, esphomeSave); code != 0 {
		http.Error(w, msg, code)
		return
	}
	writeESPHomeJSON(w, esphomeStatusNow())
}

func esphomeKeyHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	keys, _, _ := esphomeCtl.snapshot()
	if keys == nil {
		esphomeNotOn(w)
		return
	}
	text, err := keys.Text()
	if err != nil {
		log.Printf("ESPHome API: the key could not be read: %v", err)
		http.Error(w, "Unable to read the key", http.StatusInternalServerError)
		return
	}
	writeESPHomeJSON(w, map[string]string{"key": text})
}

// esphomeRegenerateKeyHandler saves the new key first and only then closes the
// connected clients, so a client that comes back at once meets the new key.
func esphomeRegenerateKeyHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	keys, _, srv := esphomeCtl.snapshot()
	if keys == nil {
		esphomeNotOn(w)
		return
	}
	text, err := keys.Regenerate()
	if err != nil {
		log.Printf("ESPHome API: the key could not be replaced: %v", err)
		http.Error(w, "Unable to replace the key", http.StatusInternalServerError)
		return
	}
	disconnected := 0
	if srv != nil {
		disconnected = srv.DisconnectClients()
	}
	log.Printf("ESPHome API: the key was replaced; %d connection(s) closed", disconnected)
	writeESPHomeJSON(w, map[string]any{"success": true, "message": "New key saved", "key": text, "disconnected": disconnected})
}
