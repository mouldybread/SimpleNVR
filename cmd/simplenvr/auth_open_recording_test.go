package main

import (
	"net/http"
	"testing"
	"time"
)

const (
	openRecordingStatePath    = "/api/recordings/open/state?camera_id=id_x"
	openRecordingSnapshotPath = "/api/recordings/open/id_abc/snapshot.mp4?frags=12"
)

// A video element cannot send the background header, so the open-recording routes are classified by path.
// Polling them must not move the idle deadline: 204 from the stub downstream before it, 401 after it, and
// never a Set-Cookie.
func TestOpenRecordingReadsNeverRenewIdleDeadline(t *testing.T) {
	for _, route := range []struct{ label, method, path string }{
		{"state", "GET", openRecordingStatePath},
		{"snapshot", "GET", openRecordingSnapshotPath},
		{"snapshot head", "HEAD", openRecordingSnapshotPath},
	} {
		route := route
		t.Run(route.label, func(t *testing.T) {
			t.Parallel()
			h := newRenewalHarness(t, 0, renewalIdle, renewalDownstream)
			deadline := h.start.Add(renewalIdle)
			valid, expired := 0, 0
			for time.Now().Before(deadline.Add(2 * probeGrace)) {
				now := time.Now()
				w := h.do(route.method, route.path, h.cookie)
				if c := setCookies(w); len(c) != 0 {
					t.Fatalf("%s %s wrote Set-Cookie: %v", route.method, route.path, c)
				}
				switch {
				case now.Before(deadline.Add(-probeGrace)):
					if w.Code != http.StatusNoContent {
						t.Fatalf("before deadline: got %d, want 204", w.Code)
					}
					valid++
				case now.After(deadline.Add(probeGrace)):
					if w.Code != http.StatusUnauthorized {
						t.Fatalf("after deadline: got %d, want 401 (the request renewed the session)", w.Code)
					}
					expired++
				}
				time.Sleep(renewalPoll)
			}
			if valid == 0 || expired == 0 {
				t.Fatalf("test did not observe both states: valid=%d expired=%d", valid, expired)
			}
			if w := h.get("/auth/session"); w.Code != http.StatusUnauthorized {
				t.Fatalf("session probe after the deadline: got %d, want 401", w.Code)
			}
		})
	}
}

// Positive control: the exemption covers exactly the open-recording reads. A path that is not clean, the bare
// prefix, a sibling that only starts the same way and an unrelated route all take the normal renewing path.
func TestOpenRecordingPathClassificationIsExact(t *testing.T) {
	for _, route := range []struct{ label, method, path string }{
		{"dot-dot", "GET", "/api/recordings/open/../cameras"},
		{"bare prefix", "GET", "/api/recordings/open/"},
		{"sibling", "GET", "/api/recordings/opened/x"},
		{"recording list", "GET", "/api/recordings/list"},
	} {
		route := route
		t.Run(route.label, func(t *testing.T) {
			t.Parallel()
			h := newRenewalHarness(t, 0, renewalIdle, renewalDownstream)
			deadline := h.start.Add(renewalIdle)
			sawCookie := false
			for time.Now().Before(deadline.Add(2 * probeGrace)) {
				w := h.do(route.method, route.path, h.cookie)
				if w.Code == http.StatusUnauthorized {
					t.Fatalf("%s %s rejected a live session: %d", route.method, route.path, w.Code)
				}
				if len(setCookies(w)) > 0 {
					sawCookie = true
				}
				time.Sleep(renewalPoll)
			}
			if !sawCookie {
				t.Fatalf("%s %s did not take the normal renewing path", route.method, route.path)
			}
			if w := h.get("/auth/session"); w.Code != http.StatusNoContent {
				t.Fatalf("session did not survive past the idle deadline: %d", w.Code)
			}
		})
	}
}

func TestOpenRecordingReadsKeepTheNormalChecks(t *testing.T) {
	t.Run("no cookie", func(t *testing.T) {
		h := newProbeHarness(t)
		w := h.do("GET", openRecordingStatePath, nil)
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("got %d, want 401", w.Code)
		}
		if c := setCookies(w); len(c) != 0 {
			t.Fatalf("unexpected Set-Cookie: %v", c)
		}
	})
	t.Run("POST", func(t *testing.T) {
		h := newProbeHarness(t)
		w := h.do("POST", openRecordingStatePath, h.cookie)
		if w.Code != http.StatusMethodNotAllowed || w.Header().Get("Allow") != "GET, HEAD" {
			t.Fatalf("got %d Allow=%q, want 405 and GET, HEAD", w.Code, w.Header().Get("Allow"))
		}
	})
}
