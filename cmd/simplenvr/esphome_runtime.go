package main

import (
	"context"
	"log"
	"os"
	"path/filepath"
	"sync"

	"simplenvr/internal/esphome"
)

// The ESPHome server accepts encrypted clients only. Plaintext is for debugging and
// is added to the encrypted service, never instead of it, when the owner sets this
// variable to 1.
const esphomeAllowPlaintextEnv = "SIMPLENVR_ESPHOME_ALLOW_PLAINTEXT"

// Setting this to 1 keeps the device from announcing itself over mDNS. It is then
// added in Home Assistant by host and port.
const esphomeDisableMDNSEnv = "SIMPLENVR_ESPHOME_DISABLE_MDNS"

func esphomeAllowPlaintext() bool { return os.Getenv(esphomeAllowPlaintextEnv) == "1" }

// esphomeAdvertiser is the mDNS announcer, or nil when the owner turned it off.
func esphomeAdvertiser() esphome.Advertiser {
	if os.Getenv(esphomeDisableMDNSEnv) == "1" {
		return nil
	}
	return esphome.AdvertiseMDNS
}

// esphomeIdentityFile sits next to the login file so it is kept between restarts
// on the same storage.
func esphomeIdentityFile(authPath string) string {
	return filepath.Join(filepath.Dir(authPath), "esphome.json")
}

// esphomeKeyFile is the pre-shared key, in the same directory as the file it is
// derived from (the login file or the identity file).
func esphomeKeyFile(siblingPath string) string {
	return filepath.Join(filepath.Dir(siblingPath), "esphome.key")
}

// esphomeControl is what the ESPHome routes act on. It is set up by startESPHome and
// is empty while the feature is off.
type esphomeControl struct {
	mu     sync.Mutex
	keys   *esphome.KeyStore
	name   string
	server *esphome.Server
}

var esphomeCtl esphomeControl

func (c *esphomeControl) configure(keys *esphome.KeyStore, name string) {
	c.mu.Lock()
	c.keys, c.name = keys, name
	c.mu.Unlock()
}

func (c *esphomeControl) setServer(s *esphome.Server) {
	c.mu.Lock()
	c.server = s
	c.mu.Unlock()
}

func (c *esphomeControl) clearServer(s *esphome.Server) {
	c.mu.Lock()
	if c.server == s {
		c.server = nil
	}
	c.mu.Unlock()
}

func (c *esphomeControl) snapshot() (*esphome.KeyStore, string, *esphome.Server) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.keys, c.name, c.server
}

func runESPHome(ctx context.Context, cfg esphome.Config) error {
	srv := esphome.New(cfg)
	esphomeCtl.setServer(srv)
	defer esphomeCtl.clearServer(srv)
	return srv.Run(ctx)
}

// startESPHome starts the ESPHome server as a background job of the shutdown gate,
// so shutdown cancels and joins it. It reports whether a job was started. A problem
// here is logged and never stops recording or the web interface.
//
// The key is made now if there is none, so a problem with the key file shows at
// start-up and not when the first client connects. The server asks the key store for
// the key at every handshake, so a key replaced through the route is used at once.
// The device announces itself over mDNS while the server listens, unless the owner
// turned that off; where multicast does not work (Docker's default bridge network)
// the announcement fails with one log line and the device is added by host and port.
func startESPHome(gate *shutdownGate, enabled, allowPlaintext bool, identityPath string, run func(context.Context, esphome.Config) error) bool {
	if !enabled {
		return false
	}
	id, err := esphome.LoadOrCreateIdentity(identityPath)
	if err != nil {
		log.Printf("ESPHome API not started: device identity file %s: %v", identityPath, err)
		return false
	}
	keyPath := esphomeKeyFile(identityPath)
	keys := esphome.NewKeyStore(keyPath)
	if _, err := keys.Text(); err != nil {
		log.Printf("ESPHome API not started: key file %s: %v", keyPath, err)
		return false
	}
	esphomeCtl.configure(keys, id.Name)
	cfg := esphome.Config{
		Identity: id, KeySource: keys.Key, AllowPlaintext: allowPlaintext,
		Advertise: esphomeAdvertiser(), Backend: newESPHomeBackend(nvr),
	}
	started := gate.startBackgroundJob(func(ctx context.Context) {
		if err := run(ctx, cfg); err != nil {
			log.Printf("ESPHome API stopped: %v", err)
		}
	})
	if started {
		if allowPlaintext {
			log.Printf("ESPHome API enabled as %s on port %d, encrypted, and plaintext too (%s=1)", id.Name, esphome.DefaultPort, esphomeAllowPlaintextEnv)
		} else {
			log.Printf("ESPHome API enabled as %s on port %d, encrypted only", id.Name, esphome.DefaultPort)
		}
		if cfg.Advertise == nil {
			log.Printf("ESPHome API: mDNS announcement is off (%s=1); add the device in Home Assistant by host and port", esphomeDisableMDNSEnv)
		}
	}
	return started
}
