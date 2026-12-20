package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"
)

const backgroundTimelinePath = "/api/timeline/recordings?start_time=2026-01-01T00%3A00%3A00.000Z&end_time=2026-01-02T00%3A00%3A00.000Z"

const backgroundEventListPath = "/api/events/list"

func backgroundDo(h *probeHarness, method, path string, cookie *http.Cookie, extra map[string]string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "https://nvr.test"+path, nil)
	r.Header.Set(backgroundHeader, "1")
	for k, v := range extra {
		r.Header.Set(k, v)
	}
	if cookie != nil {
		r.AddCookie(cookie)
	}
	w := httptest.NewRecorder()
	h.handler.ServeHTTP(w, r)
	return w
}

// Polling the timeline or the event list with the background header must not
// move the idle deadline: 204 from the stub downstream before it, 401 after it,
// and never a Set-Cookie.
func TestBackgroundReadNeverRenewsIdleDeadline(t *testing.T) {
	for _, route := range []struct{ name, path string }{
		{"timeline", backgroundTimelinePath},
		{"event_list", backgroundEventListPath},
	} {
		route := route
		t.Run(route.name, func(t *testing.T) {
			t.Parallel()
			h := newRenewalHarness(t, 0, renewalIdle, renewalDownstream)
			deadline := h.start.Add(renewalIdle)
			valid, expired := 0, 0
			for time.Now().Before(deadline.Add(2 * probeGrace)) {
				now := time.Now()
				w := backgroundDo(h, "GET", route.path, h.cookie, nil)
				if c := setCookies(w); len(c) != 0 {
					t.Fatalf("background read wrote Set-Cookie: %v", c)
				}
				switch {
				case now.Before(deadline.Add(-probeGrace)):
					if w.Code != http.StatusNoContent {
						t.Fatalf("before deadline: got %d, want 204", w.Code)
					}
					valid++
				case now.After(deadline.Add(probeGrace)):
					if w.Code != http.StatusUnauthorized {
						t.Fatalf("after deadline: got %d, want 401 (background read renewed the session)", w.Code)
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

// Positive control: the header must not turn off renewal anywhere else. The same
// header on other routes and methods keeps the session alive past the deadline.
func TestBackgroundHeaderIgnoredOnOtherRoutes(t *testing.T) {
	for _, route := range []struct{ method, path string }{
		{"GET", "/api/cameras"},
		{"POST", "/api/record/start"},
	} {
		route := route
		t.Run(route.method+" "+route.path, func(t *testing.T) {
			t.Parallel()
			h := newRenewalHarness(t, 0, renewalIdle, renewalDownstream)
			deadline := h.start.Add(renewalIdle)
			sawCookie := false
			for time.Now().Before(deadline.Add(2 * probeGrace)) {
				w := backgroundDo(h, route.method, route.path, h.cookie, nil)
				if w.Code == http.StatusUnauthorized {
					t.Fatalf("%s %s rejected a live session: %d", route.method, route.path, w.Code)
				}
				if len(setCookies(w)) > 0 {
					sawCookie = true
				}
				time.Sleep(renewalPoll)
			}
			if !sawCookie {
				t.Fatalf("%s %s with the background header did not take the normal renewing path", route.method, route.path)
			}
			if w := h.get("/auth/session"); w.Code != http.StatusNoContent {
				t.Fatalf("session did not survive past the idle deadline: %d", w.Code)
			}
		})
	}
}

func TestBackgroundReadStatusMatrix(t *testing.T) {
	noCookie := func(t *testing.T, w *httptest.ResponseRecorder) {
		t.Helper()
		if c := setCookies(w); len(c) != 0 {
			t.Fatalf("unexpected Set-Cookie: %v", c)
		}
	}
	t.Run("valid session", func(t *testing.T) {
		h := newProbeHarness(t)
		w := backgroundDo(h, "GET", backgroundTimelinePath, h.cookie, nil)
		if w.Code != http.StatusNoContent {
			t.Fatalf("got %d, want 204", w.Code)
		}
		if w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("Cache-Control: %q", w.Header().Get("Cache-Control"))
		}
		noCookie(t, w)
	})
	t.Run("event list", func(t *testing.T) {
		h := newProbeHarness(t)
		w := backgroundDo(h, "GET", backgroundEventListPath, h.cookie, nil)
		if w.Code != http.StatusNoContent {
			t.Fatalf("got %d, want 204", w.Code)
		}
		noCookie(t, w)
	})
	t.Run("HEAD", func(t *testing.T) {
		h := newProbeHarness(t)
		w := backgroundDo(h, "HEAD", backgroundTimelinePath, h.cookie, nil)
		if w.Code != http.StatusNoContent {
			t.Fatalf("got %d, want 204", w.Code)
		}
		noCookie(t, w)
	})
	t.Run("no cookie", func(t *testing.T) {
		h := newProbeHarness(t)
		w := backgroundDo(h, "GET", backgroundTimelinePath, nil, nil)
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("got %d, want 401", w.Code)
		}
		noCookie(t, w)
	})
	t.Run("unknown token", func(t *testing.T) {
		h := newProbeHarness(t)
		w := backgroundDo(h, "GET", backgroundTimelinePath, &http.Cookie{Name: h.cookie.Name, Value: "not-a-session"}, nil)
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("got %d, want 401", w.Code)
		}
		noCookie(t, w)
	})
	t.Run("credential change", func(t *testing.T) {
		h := newProbeHarness(t)
		h.cfg.EventTokenHash = ""
		if err := writeAuthConfig(h.a.path, h.cfg); err != nil {
			t.Fatal(err)
		}
		w := backgroundDo(h, "GET", backgroundTimelinePath, h.cookie, nil)
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("got %d, want 401", w.Code)
		}
		noCookie(t, w)
	})
	t.Run("bearer token is not a session", func(t *testing.T) {
		h := newProbeHarness(t)
		w := backgroundDo(h, "GET", backgroundTimelinePath, h.cookie, map[string]string{"Authorization": "Bearer 0123456789abcdef0123456789abcdef"})
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("got %d, want 401", w.Code)
		}
		noCookie(t, w)
	})
	t.Run("authentication unavailable", func(t *testing.T) {
		h := newProbeHarness(t)
		if err := os.Chmod(h.a.path, 0644); err != nil {
			t.Fatal(err)
		}
		w := backgroundDo(h, "GET", backgroundTimelinePath, h.cookie, nil)
		if w.Code != http.StatusServiceUnavailable {
			t.Fatalf("got %d, want 503", w.Code)
		}
	})
	t.Run("POST is not a background read", func(t *testing.T) {
		h := newProbeHarness(t)
		w := backgroundDo(h, "POST", backgroundTimelinePath, h.cookie, nil)
		if w.Code != http.StatusMethodNotAllowed || w.Header().Get("Allow") != "GET, HEAD" {
			t.Fatalf("got %d Allow=%q, want 405 and GET, HEAD", w.Code, w.Header().Get("Allow"))
		}
	})
}
