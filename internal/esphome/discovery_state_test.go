package esphome

import (
	"context"
	"fmt"
	"testing"
)

func TestDiscoveryStateOffWithoutAnAnnouncer(t *testing.T) {
	srv, _ := runMDNSTestServer(t, nil, &logLines{})
	if got := srv.Discovery(); got != "off" {
		t.Fatalf("Discovery = %q, want off", got)
	}
}

func TestDiscoveryStateAnnouncingWhileTheAnnouncerRuns(t *testing.T) {
	adv := func(ctx context.Context, d Discovery) error {
		<-ctx.Done()
		return ctx.Err()
	}
	srv, _ := runMDNSTestServer(t, adv, &logLines{})
	eventuallyTrue(t, "state announcing", func() bool { return srv.Discovery() == "announcing" })
}

func TestDiscoveryStateFailedAfterAnError(t *testing.T) {
	adv := func(ctx context.Context, d Discovery) error { return fmt.Errorf("no multicast") }
	srv, _ := runMDNSTestServer(t, adv, &logLines{})
	eventuallyTrue(t, "state failed", func() bool { return srv.Discovery() == "failed" })
}
