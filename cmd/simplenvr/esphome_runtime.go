package main

import (
	"context"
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

// esphomeControl is what the ESPHome routes act on. The manager sets it up when the
// server starts and clears it when the feature is turned off.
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
