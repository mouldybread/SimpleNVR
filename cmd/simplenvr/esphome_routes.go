package main

import (
	"encoding/json"
	"log"
	"net"
	"net/http"
)

// The routes sit behind the session check, like every other /api route, so they need
// a signed-in browser session. The auth layer already sends Cache-Control: no-store
// and refuses a cross-origin POST.
//
//	GET  /api/esphome/status          on or off, name, port, connections; never the key
//	GET  /api/esphome/key             the key Home Assistant asks for
//	POST /api/esphome/regenerate-key  a new key; every client is disconnected
//
// While the feature is off the key routes answer 503 and make no file.
const (
	esphomeStatusPath        = "/api/esphome/status"
	esphomeKeyPath           = "/api/esphome/key"
	esphomeRegenerateKeyPath = "/api/esphome/regenerate-key"
)

func init() {
	// A POST route is a tracked mutation, so the shutdown gate waits for a key being
	// saved. The two GET routes need no entry: paths outside mutationPaths accept GET
	// and HEAD.
	mutationPaths[esphomeRegenerateKeyPath] = true
	http.HandleFunc(esphomeStatusPath, esphomeStatusHandler)
	http.HandleFunc(esphomeKeyPath, esphomeKeyHandler)
	http.HandleFunc(esphomeRegenerateKeyPath, esphomeRegenerateKeyHandler)
}

func writeESPHomeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	json.NewEncoder(w).Encode(v)
}

func esphomeNotOn(w http.ResponseWriter) {
	http.Error(w, "ESPHome is not turned on", http.StatusServiceUnavailable)
}

type esphomeStatus struct {
	Enabled bool   `json:"enabled"`
	Running bool   `json:"running"`
	Name    string `json:"name,omitempty"`
	Port    int    `json:"port,omitempty"`
	Clients int    `json:"clients"`
}

// esphomeStatusHandler never returns the key. running is whether the server has its
// port open now; enabled with running false means the port could not be opened and
// the server is trying again.
func esphomeStatusHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	_, name, srv := esphomeCtl.snapshot()
	st := esphomeStatus{Enabled: esphomeEnabled.get(), Name: name}
	if srv != nil && srv.Listening() {
		st.Running = true
		st.Clients = srv.Connections()
		if a, ok := srv.Addr().(*net.TCPAddr); ok {
			st.Port = a.Port
		}
	}
	writeESPHomeJSON(w, st)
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
