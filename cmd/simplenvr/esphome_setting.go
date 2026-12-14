package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"sync"
)

// The ESPHome on/off setting is saved in cameras.json as the top-level key
// esphome_enabled, beside max_filesystem_used_percent. A missing key means off. A
// present but invalid value is an error, like the ceiling. The key is written only
// when the feature is on, so a file that never turned it on stays byte for byte as
// it was, and an older build that rewrites the file drops the key (the feature is
// then off, which is the safe direction).

var errESPHomeEnabled = errors.New("esphome_enabled must be true or false")

type esphomeEnabledSetting struct {
	mu      sync.RWMutex
	enabled bool
}

func (s *esphomeEnabledSetting) get() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.enabled
}

func (s *esphomeEnabledSetting) set(enabled bool) {
	s.mu.Lock()
	s.enabled = enabled
	s.mu.Unlock()
}

// esphomeEnabled is off until configuration says otherwise.
var esphomeEnabled = &esphomeEnabledSetting{}

// parseESPHomeEnabledValue accepts only the JSON literals true and false. A
// string, number or null is refused.
func parseESPHomeEnabledValue(raw []byte) (bool, error) {
	switch string(bytes.TrimSpace(raw)) {
	case "true":
		return true, nil
	case "false":
		return false, nil
	}
	return false, errESPHomeEnabled
}

// storedESPHomeEnabled reads the top-level key from configuration. A missing key
// is off; a present but invalid value is an error.
func storedESPHomeEnabled(raw []byte) (bool, error) {
	var doc struct {
		Value json.RawMessage `json:"esphome_enabled"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return false, err
	}
	if doc.Value == nil {
		return false, nil
	}
	return parseESPHomeEnabledValue(doc.Value)
}

// persistedDocumentFile is what saveAtWithWriter writes: persistedDocument plus the
// ESPHome key. persistedDocument stays as it is so the ceiling code is untouched.
type persistedDocumentFile struct {
	persistedDocument
	ESPHomeEnabled bool `json:"esphome_enabled,omitempty"`
}
