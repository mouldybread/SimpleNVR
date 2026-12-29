package main

import (
	"net/http"
	"path"
	"strings"
)

// backgroundHeader marks a request the dashboard makes on its own, without the
// user doing anything. Such a request must not keep a session alive, or an
// unattended page would never time out.
const backgroundHeader = "X-SimpleNVR-Background"

// backgroundReadPaths is the whole allowlist. A path is added only when its
// handler never needs to write to the session. The header is ignored anywhere
// else, so a page cannot opt an arbitrary request out of renewal.
// /api/events/list only reads the event list; the timeline refresh polls it so
// new event markers appear without a reload.
var backgroundReadPaths = map[string]bool{
	"/api/timeline/recordings": true,
	"/api/events/list":         true,
	"/api/operations":          true,
}

// openRecordingPrefix is the route family for recordings that are still being
// written (issue 53, checkpoint 3). A video element cannot send the background
// header, so these requests are classified by path instead. Every request
// under the prefix is made by the page on its own, so none of them may keep an
// idle session alive. Only GET and HEAD, and only a path that is already
// clean, so a crafted path cannot borrow the exemption for another route.
const openRecordingPrefix = "/api/recordings/open/"

func isOpenRecordingRead(r *http.Request) bool {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return false
	}
	p := r.URL.Path
	return strings.HasPrefix(p, openRecordingPrefix) && len(p) > len(openRecordingPrefix) && path.Clean(p) == p
}

func isBackgroundRead(r *http.Request) bool {
	if isOpenRecordingRead(r) {
		return true
	}
	if r.Header.Get(backgroundHeader) != "1" {
		return false
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return false
	}
	return backgroundReadPaths[r.URL.Path]
}

// serveBackground loads the session the way checkSession does: without the
// session middleware, so nothing is committed and no cookie is written, and the
// idle deadline stays where it was. The loaded session is then handed to the
// normal protected handler, so credential version, method policy and header
// cleaning are identical to any other request. A request without a session
// cookie is refused here, because the protected handler needs a loaded session.
func (a *authManager) serveBackground(protected http.Handler, w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	cookie, err := r.Cookie(a.sessions.Cookie.Name)
	if err != nil || cookie.Value == "" {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}
	ctx, err := a.sessions.Load(r.Context(), cookie.Value)
	if err != nil {
		http.Error(w, "Authentication unavailable", http.StatusServiceUnavailable)
		return
	}
	protected.ServeHTTP(w, r.WithContext(ctx))
}
