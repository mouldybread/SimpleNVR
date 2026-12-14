package esphome

import (
	"context"
	"fmt"

	"github.com/brutella/dnssd"
)

// AdvertiseMDNS is the Advertiser for production. It announces d as
// <name>._esphomelib._tcp.local. on every interface that has multicast, with the host
// name <name>.local, and stops, with a goodbye, when ctx is done.
//
// This is the only file that uses github.com/brutella/dnssd. The responder probes
// first; if the name is taken on the network it picks another instance name.
func AdvertiseMDNS(ctx context.Context, d Discovery) error {
	svc, err := dnssd.NewService(dnssd.Config{
		Name:   d.Name,
		Type:   mdnsServiceType,
		Domain: "local",
		Host:   d.Name,
		Text:   d.Text,
		Port:   d.Port,
	})
	if err != nil {
		return fmt.Errorf("mDNS service: %w", err)
	}
	rp, err := dnssd.NewResponder()
	if err != nil {
		return fmt.Errorf("mDNS responder: %w", err)
	}
	if _, err := rp.Add(svc); err != nil {
		return fmt.Errorf("mDNS add service: %w", err)
	}
	return rp.Respond(ctx)
}
