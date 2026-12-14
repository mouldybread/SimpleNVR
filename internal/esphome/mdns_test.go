package esphome

import (
	"context"
	"fmt"
	"net"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestMDNSMACHasNoSeparatorsAndIsLowercase(t *testing.T) {
	if got := mdnsMAC("02:AB:CD:EF:01:23"); got != "02abcdef0123" {
		t.Fatalf("got %q", got)
	}
}

func TestDiscoveryRecords(t *testing.T) {
	id := Identity{Name: "simplenvr-0a1b", MAC: "02:AB:CD:EF:01:23"}
	d := discoveryFor(id, &net.TCPAddr{Port: 6053}, true)
	if d.Name != "simplenvr-0a1b" || d.Port != 6053 {
		t.Fatalf("discovery = %+v", d)
	}
	want := map[string]string{
		"friendly_name":  "SimpleNVR",
		"version":        ESPHomeVersion,
		"mac":            "02abcdef0123",
		"api_encryption": "Noise_NNpsk0_25519_ChaChaPoly_SHA256",
	}
	if len(d.Text) != len(want) {
		t.Fatalf("records = %v, want exactly %v", d.Text, want)
	}
	for k, v := range want {
		if d.Text[k] != v {
			t.Errorf("%s = %q, want %q", k, d.Text[k], v)
		}
	}
}

func TestDiscoveryWithoutAKeyHasNoEncryptionRecord(t *testing.T) {
	id := Identity{Name: "simplenvr-0a1b", MAC: "02:AB:CD:EF:01:23"}
	d := discoveryFor(id, &net.TCPAddr{Port: 6053}, false)
	for k := range d.Text {
		if strings.HasPrefix(k, "api_encryption") {
			t.Fatalf("record %s without a key", k)
		}
	}
}

func TestDiscoveryPortFollowsTheListener(t *testing.T) {
	id := Identity{Name: "simplenvr-0a1b", MAC: "02:AB:CD:EF:01:23"}
	if d := discoveryFor(id, &net.TCPAddr{Port: 40123}, true); d.Port != 40123 {
		t.Fatalf("port = %d", d.Port)
	}
	if d := discoveryFor(id, nil, true); d.Port != DefaultPort {
		t.Fatalf("port with no address = %d, want %d", d.Port, DefaultPort)
	}
}

type logLines struct {
	mu    sync.Mutex
	lines []string
}

func (l *logLines) logf(format string, args ...any) {
	l.mu.Lock()
	l.lines = append(l.lines, fmt.Sprintf(format, args...))
	l.mu.Unlock()
}

func (l *logLines) joined() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return strings.Join(l.lines, "\n")
}

// runMDNSTestServer starts a server on a free local port. The returned stop function
// cancels it and waits for Run to return; it may be called more than once, and the
// test calls it once more at the end.
func runMDNSTestServer(t *testing.T, adv Advertiser, logs *logLines) (*Server, func()) {
	t.Helper()
	id, err := NewIdentity()
	if err != nil {
		t.Fatal(err)
	}
	srv := New(Config{
		Addr: "127.0.0.1:0", Identity: id, AllowPlaintext: true, Advertise: adv,
		RetryInterval: 20 * time.Millisecond, Logf: logs.logf,
	})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- srv.Run(ctx) }()
	select {
	case <-srv.Ready():
	case err := <-done:
		t.Fatalf("stopped before listening: %v", err)
	case <-time.After(3 * time.Second):
		t.Fatal("not listening")
	}
	var once sync.Once
	stop := func() {
		once.Do(func() {
			cancel()
			select {
			case err := <-done:
				if err != nil {
					t.Errorf("Run: %v", err)
				}
			case <-time.After(3 * time.Second):
				t.Error("Run did not return after cancel")
			}
		})
	}
	t.Cleanup(stop)
	return srv, stop
}

func TestServerAnnouncesOnceListeningAndStopsWithIt(t *testing.T) {
	got := make(chan Discovery, 1)
	var returned sync.WaitGroup
	returned.Add(1)
	adv := func(ctx context.Context, d Discovery) error {
		defer returned.Done()
		got <- d
		<-ctx.Done()
		return ctx.Err()
	}
	logs := &logLines{}
	srv, stop := runMDNSTestServer(t, adv, logs)
	select {
	case d := <-got:
		port := srv.Addr().(*net.TCPAddr).Port
		if d.Port != port || d.Name != srv.cfg.Identity.Name || d.Text["mac"] != mdnsMAC(srv.cfg.Identity.MAC) {
			t.Fatalf("announced %+v, server on port %d", d, port)
		}
		if d.Text["api_encryption"] != "" {
			t.Fatalf("announced encryption without a key: %v", d.Text)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("nothing was announced")
	}
	stop()
	done := make(chan struct{})
	go func() { returned.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("the announcer was still running after Run returned")
	}
	if strings.Contains(logs.joined(), "mDNS") {
		t.Fatalf("a normal stop was logged as a problem: %s", logs.joined())
	}
}

func TestAnnouncementFailureIsLoggedOnceRetriedAndNeverStopsTheAPI(t *testing.T) {
	var mu sync.Mutex
	calls := 0
	second := make(chan struct{})
	adv := func(ctx context.Context, d Discovery) error {
		mu.Lock()
		calls++
		n := calls
		mu.Unlock()
		switch {
		case n <= 3:
			return fmt.Errorf("no multicast")
		case n == 4:
			close(second)
		}
		<-ctx.Done()
		return ctx.Err()
	}
	logs := &logLines{}
	srv, _ := runMDNSTestServer(t, adv, logs)
	select {
	case <-second:
	case <-time.After(3 * time.Second):
		t.Fatal("the announcer was not tried again")
	}
	c, err := net.DialTimeout("tcp", srv.Addr().String(), time.Second)
	if err != nil {
		t.Fatalf("the API is not serving: %v", err)
	}
	c.Close()
	out := logs.joined()
	if n := strings.Count(out, "no multicast"); n != 1 {
		t.Fatalf("the same failure was logged %d times:\n%s", n, out)
	}
	if !strings.Contains(out, "add it by host and port") {
		t.Fatalf("the log does not say what to do:\n%s", out)
	}
}

func TestNoAnnouncerMeansNoAnnouncement(t *testing.T) {
	logs := &logLines{}
	srv, stop := runMDNSTestServer(t, nil, logs)
	c, err := net.DialTimeout("tcp", srv.Addr().String(), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	c.Close()
	stop()
	if strings.Contains(logs.joined(), "mDNS") {
		t.Fatalf("unexpected mDNS log: %s", logs.joined())
	}
}
