package main

import (
	"context"
	"log"
	"os"
	"path/filepath"

	"simplenvr/internal/esphome"
)

// Until the encrypted handshake exists (CP6) the ESPHome server speaks plaintext
// only, so it starts only when the owner has both turned the feature on in
// cameras.json and set this variable to 1. It is meant for testing.
const esphomeAllowPlaintextEnv = "SIMPLENVR_ESPHOME_ALLOW_PLAINTEXT"

func esphomeAllowPlaintext() bool { return os.Getenv(esphomeAllowPlaintextEnv) == "1" }

// esphomeIdentityFile sits next to the login file so it is kept between restarts
// on the same storage.
func esphomeIdentityFile(authPath string) string {
	return filepath.Join(filepath.Dir(authPath), "esphome.json")
}

func runESPHome(ctx context.Context, cfg esphome.Config) error {
	return esphome.New(cfg).Run(ctx)
}

// startESPHome starts the ESPHome server as a background job of the shutdown gate,
// so shutdown cancels and joins it. It reports whether a job was started. A problem
// here is logged and never stops recording or the web interface.
func startESPHome(gate *shutdownGate, enabled, allowPlaintext bool, identityPath string, run func(context.Context, esphome.Config) error) bool {
	if !enabled {
		return false
	}
	if !allowPlaintext {
		log.Printf("ESPHome API is turned on but not started: encryption is not available yet. Set %s=1 to test with plaintext.", esphomeAllowPlaintextEnv)
		return false
	}
	id, err := esphome.LoadOrCreateIdentity(identityPath)
	if err != nil {
		log.Printf("ESPHome API not started: device identity file %s: %v", identityPath, err)
		return false
	}
	cfg := esphome.Config{Identity: id, AllowPlaintext: allowPlaintext, Backend: newESPHomeBackend(nvr)}
	started := gate.startBackgroundJob(func(ctx context.Context) {
		if err := run(ctx, cfg); err != nil {
			log.Printf("ESPHome API stopped: %v", err)
		}
	})
	if started {
		log.Printf("ESPHome API enabled as %s on port %d", id.Name, esphome.DefaultPort)
	}
	return started
}
