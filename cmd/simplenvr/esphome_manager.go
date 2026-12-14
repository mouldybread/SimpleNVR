package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"sync"
	"time"

	"simplenvr/internal/esphome"
)

// esphomeManager starts and stops the ESPHome server while SimpleNVR runs, so the
// on/off setting takes effect at once. The server is one background job of the
// shutdown gate: shutting the application down still cancels and joins it.
type esphomeManager struct {
	gate           *shutdownGate
	allowPlaintext bool
	identityPath   string
	run            func(context.Context, esphome.Config) error

	mu     sync.Mutex
	cancel context.CancelFunc
	done   chan struct{}
}

var (
	esphomeMgrMu sync.Mutex
	esphomeMgr   *esphomeManager
)

func setESPHomeManager(m *esphomeManager) {
	esphomeMgrMu.Lock()
	esphomeMgr = m
	esphomeMgrMu.Unlock()
}

func currentESPHomeManager() *esphomeManager {
	esphomeMgrMu.Lock()
	defer esphomeMgrMu.Unlock()
	return esphomeMgr
}

var errESPHomeShuttingDown = errors.New("the application is shutting down")

// stopWait is how long stop waits for the server to end. The server closes its
// connections at once; the wait is mostly the mDNS goodbye.
const esphomeStopWait = 10 * time.Second

// running reports whether a server job is alive. The caller holds m.mu.
func (m *esphomeManager) running() bool {
	if m.done == nil {
		return false
	}
	select {
	case <-m.done:
		return false
	default:
		return true
	}
}

// start makes sure the server is running and returns nil when it is. The identity and
// key files are made now if there are none, so a problem with either is reported to
// the caller and not found at the first client. A server that ended on its own is
// started again.
func (m *esphomeManager) start() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.running() {
		return nil
	}
	id, err := esphome.LoadOrCreateIdentity(m.identityPath)
	if err != nil {
		return fmt.Errorf("device identity file %s: %w", m.identityPath, err)
	}
	keyPath := esphomeKeyFile(m.identityPath)
	keys := esphome.NewKeyStore(keyPath)
	if _, err := keys.Text(); err != nil {
		return fmt.Errorf("key file %s: %w", keyPath, err)
	}
	cfg := esphome.Config{
		Identity: id, KeySource: keys.Key, AllowPlaintext: m.allowPlaintext,
		Advertise: esphomeAdvertiser(), Backend: newESPHomeBackend(nvr),
	}
	jobCtx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	run := m.run
	ok := m.gate.startBackgroundJob(func(ctx context.Context) {
		defer close(done)
		defer cancel()
		// Application shutdown cancels ctx; cancelling the job context stops the server.
		stopWatching := context.AfterFunc(ctx, cancel)
		defer stopWatching()
		if err := run(jobCtx, cfg); err != nil {
			log.Printf("ESPHome API stopped: %v", err)
		}
	})
	if !ok {
		cancel()
		return errESPHomeShuttingDown
	}
	m.cancel, m.done = cancel, done
	esphomeCtl.configure(keys, id.Name)
	if m.allowPlaintext {
		log.Printf("ESPHome API enabled as %s on port %d, encrypted, and plaintext too (%s=1)", id.Name, esphome.DefaultPort, esphomeAllowPlaintextEnv)
	} else {
		log.Printf("ESPHome API enabled as %s on port %d, encrypted only", id.Name, esphome.DefaultPort)
	}
	if cfg.Advertise == nil {
		log.Printf("ESPHome API: mDNS announcement is off (%s=1); add the device in Home Assistant by host and port", esphomeDisableMDNSEnv)
	}
	return nil
}

// stop ends the server, waits for it, and clears what the key routes use, so they
// answer 503 while the feature is off. It is safe to call when nothing runs.
func (m *esphomeManager) stop() {
	m.mu.Lock()
	cancel, done := m.cancel, m.done
	m.cancel, m.done = nil, nil
	m.mu.Unlock()
	if cancel != nil {
		cancel()
		select {
		case <-done:
		case <-time.After(esphomeStopWait):
			log.Printf("ESPHome API: the server did not stop within %s", esphomeStopWait)
		}
		log.Printf("ESPHome API turned off")
	}
	esphomeCtl.configure(nil, "")
}

// startESPHome is called once from main. It makes the manager that the settings route
// uses, and starts the server when the saved setting is on. It reports whether a
// server was started. A problem is logged and never stops recording or the web
// interface.
func startESPHome(gate *shutdownGate, enabled, allowPlaintext bool, identityPath string, run func(context.Context, esphome.Config) error) bool {
	m := &esphomeManager{gate: gate, allowPlaintext: allowPlaintext, identityPath: identityPath, run: run}
	setESPHomeManager(m)
	if !enabled {
		return false
	}
	if err := m.start(); err != nil {
		log.Printf("ESPHome API not started: %v", err)
		return false
	}
	return true
}
