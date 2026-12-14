package esphome

import (
	"context"
	"net"
	"strings"
	"time"
)

// Discovery is what is announced over mDNS so Home Assistant finds the device by
// itself. It claims only what the protocol needs: no platform, board or config hash,
// which only mean something for an ESP device.
type Discovery struct {
	Name string // instance name and host name, the device name
	Port int
	Text map[string]string
}

// Advertiser announces d until ctx is done. It returns an error when it cannot
// announce, for example when the network has no multicast. The server calls it once
// the port is open and tries again later after an error; it never stops the API
// because of one.
type Advertiser func(ctx context.Context, d Discovery) error

const (
	mdnsServiceType = "_esphomelib._tcp"
	// The text ESPHome publishes for a device with an API key.
	mdnsEncryption = "Noise_NNpsk0_25519_ChaChaPoly_SHA256"
)

// The state of the announcement, for the status answer.
const (
	discoveryStarting int32 = iota
	discoveryAnnouncing
	discoveryFailed
)

// Discovery says what the announcement is doing: "off" when there is no announcer,
// "starting" before the first try, "announcing" while the announcer runs, and
// "failed" after it returned an error (it is tried again). "announcing" means the
// responder is running; whether the network carries multicast to Home Assistant is
// not something the server can know.
func (s *Server) Discovery() string {
	if s.cfg.Advertise == nil {
		return "off"
	}
	switch s.discovery.Load() {
	case discoveryAnnouncing:
		return "announcing"
	case discoveryFailed:
		return "failed"
	}
	return "starting"
}

// mdnsMAC is the form ESPHome uses in its "mac" record: lowercase hex, no
// separators. (The API's DeviceInfo keeps the colons.)
func mdnsMAC(mac string) string {
	return strings.ToLower(strings.ReplaceAll(mac, ":", ""))
}

// discoveryFor builds the announcement for a server listening on addr.
func discoveryFor(id Identity, addr net.Addr, encrypted bool) Discovery {
	txt := map[string]string{
		"friendly_name": "SimpleNVR",
		"version":       ESPHomeVersion,
		"mac":           mdnsMAC(id.MAC),
	}
	if encrypted {
		txt["api_encryption"] = mdnsEncryption
	}
	d := Discovery{Name: id.Name, Port: DefaultPort, Text: txt}
	if a, ok := addr.(*net.TCPAddr); ok && a.Port != 0 {
		d.Port = a.Port
	}
	return d
}

// advertiseLoop runs the advertiser until ctx is done. A failure is logged once per
// kind and tried again after RetryInterval, so a network that gets multicast later
// starts to announce without a restart.
func (s *Server) advertiseLoop(ctx context.Context, d Discovery) {
	last := ""
	for ctx.Err() == nil {
		s.discovery.Store(discoveryAnnouncing)
		err := s.cfg.Advertise(ctx, d)
		if ctx.Err() != nil {
			return
		}
		s.discovery.Store(discoveryFailed)
		msg := "the announcement ended"
		if err != nil {
			msg = err.Error()
		}
		if msg != last {
			s.logf("ESPHome API: mDNS announcement stopped: %s; Home Assistant will not find this device by itself, so add it by host and port. Trying again in %s", msg, s.cfg.RetryInterval)
			last = msg
		}
		select {
		case <-time.After(s.cfg.RetryInterval):
		case <-ctx.Done():
			return
		}
	}
}
