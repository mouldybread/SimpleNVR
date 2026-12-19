package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

// A camera with a registered session and a folder of its own. The session is ended when the test is over.
func openTimelineFixture(t *testing.T, id string, hybrid bool) *NVR {
	t.Helper()
	label := "Front_" + id
	openRecordings.begin(id, label, hybrid)
	t.Cleanup(func() { openRecordings.end(id, label) })
	return &NVR{cameras: map[string]*Camera{id: {ID: id, Name: "Front", RecordDir: t.TempDir()}}}
}

// One fixed window per test: the window is part of the validator, so it must not move between requests.
func openTimelineWindow(centre time.Time, half time.Duration) string {
	return "start_time=" + url.QueryEscape(centre.Add(-half).UTC().Format(time.RFC3339Nano)) +
		"&end_time=" + url.QueryEscape(centre.Add(half).UTC().Format(time.RFC3339Nano))
}

func openTimelineGet(n *NVR, query, ifNoneMatch string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("GET", "https://nvr.test/api/timeline/recordings?"+query, nil)
	if ifNoneMatch != "" {
		r.Header.Set("If-None-Match", ifNoneMatch)
	}
	w := httptest.NewRecorder()
	serveTimelineRecordings(w, r, n)
	return w
}

func decodeTimeline(t *testing.T, w *httptest.ResponseRecorder) []TimelineSegment {
	t.Helper()
	if w.Code != http.StatusOK {
		t.Fatalf("timeline: %d %s", w.Code, w.Body.String())
	}
	var segments []TimelineSegment
	if err := json.Unmarshal(w.Body.Bytes(), &segments); err != nil {
		t.Fatal(err)
	}
	return segments
}

func TestTimelineOpenEntryIsOptIn(t *testing.T) {
	n := openTimelineFixture(t, "tlopt", true)
	window := openTimelineWindow(time.Now(), time.Hour)

	plain := openTimelineGet(n, window, "")
	if plain.Code != http.StatusOK || strings.TrimSpace(plain.Body.String()) != "[]" {
		t.Fatalf("without include_open: %d %q", plain.Code, plain.Body.String())
	}
	for _, extra := range []string{"&include_open=0", "&include_open=true", "&include_open="} {
		if w := openTimelineGet(n, window+extra, ""); strings.TrimSpace(w.Body.String()) != "[]" {
			t.Fatalf("%s should not opt in: %q", extra, w.Body.String())
		}
	}

	state, _ := openRecordings.current("tlopt")
	segments := decodeTimeline(t, openTimelineGet(n, window+"&include_open=1", ""))
	if len(segments) != 1 {
		t.Fatalf("got %d entries, want 1: %+v", len(segments), segments)
	}
	s := segments[0]
	if !s.InProgress || s.CameraID != "tlopt" || s.CameraName != "Front" || s.OpenID != state.ID || s.OpenGeneration != state.Generation || s.FilePath != "" || s.Size != 0 {
		t.Fatalf("entry: %+v, registry %+v", s, state)
	}
	if !s.StartTime.Equal(state.OpenedAt) || s.EndTime.Before(s.StartTime) {
		t.Fatalf("entry times %v to %v, opened at %v", s.StartTime, s.EndTime, state.OpenedAt)
	}
}

func TestTimelineOpenEntryOnlyForAReadableRunningSession(t *testing.T) {
	window := openTimelineWindow(time.Now(), time.Hour)

	plain := openTimelineFixture(t, "tlplain", false)
	if got := decodeTimeline(t, openTimelineGet(plain, window+"&include_open=1", "")); len(got) != 0 {
		t.Fatalf("a session that writes a normal MP4 got an entry: %+v", got)
	}

	ended := openTimelineFixture(t, "tlended", true)
	openRecordings.end("tlended", "Front_tlended")
	if got := decodeTimeline(t, openTimelineGet(ended, window+"&include_open=1", "")); len(got) != 0 {
		t.Fatalf("an ended session got an entry: %+v", got)
	}

	past := openTimelineFixture(t, "tlpast", true)
	old := openTimelineWindow(time.Now().Add(-72*time.Hour), time.Hour)
	if got := decodeTimeline(t, openTimelineGet(past, old+"&include_open=1", "")); len(got) != 0 {
		t.Fatalf("a window in the past got an entry: %+v", got)
	}
	future := openTimelineWindow(time.Now().Add(72*time.Hour), time.Hour)
	if got := decodeTimeline(t, openTimelineGet(past, future+"&include_open=1", "")); len(got) != 0 {
		t.Fatalf("a window in the future got an entry: %+v", got)
	}

	// An entry exists only for the cameras that were asked for.
	n := openTimelineFixture(t, "tlone", true)
	other := openTimelineFixture(t, "tltwo", true)
	n.cameras["tltwo"] = other.cameras["tltwo"]
	got := decodeTimeline(t, openTimelineGet(n, window+"&include_open=1&camera_id=tltwo", ""))
	if len(got) != 1 || got[0].CameraID != "tltwo" {
		t.Fatalf("camera filter: %+v", got)
	}
	if got := decodeTimeline(t, openTimelineGet(n, window+"&include_open=1", "")); len(got) != 2 || got[0].CameraID != "tlone" && got[1].CameraID != "tlone" {
		t.Fatalf("both cameras: %+v", got)
	}
}

func TestTimelineOpenEntryETag(t *testing.T) {
	n := openTimelineFixture(t, "tletag", true)
	window := openTimelineWindow(time.Now(), time.Hour)

	plainFirst := openTimelineGet(n, window, "")
	openFirst := openTimelineGet(n, window+"&include_open=1", "")
	plainTag, openTag := plainFirst.Header().Get("ETag"), openFirst.Header().Get("ETag")
	if plainTag == "" || openTag == "" || plainTag == openTag {
		t.Fatalf("ETags: plain %q, with open entry %q", plainTag, openTag)
	}
	firstEntry := decodeTimeline(t, openFirst)
	if len(firstEntry) != 1 {
		t.Fatalf("entries: %+v", firstEntry)
	}

	// While the same open file grows, nothing changes: 304 for both.
	if w := openTimelineGet(n, window+"&include_open=1", openTag); w.Code != http.StatusNotModified || w.Header().Get("ETag") != openTag {
		t.Fatalf("unchanged state: %d ETag %q", w.Code, w.Header().Get("ETag"))
	}

	// The muxer closes the file and starts the next one: the open entry changes, a plain request does not.
	openRecordings.rotate("tletag", "Front_tletag", "20260101_000000_Front_tletag.mp4.tmp")
	if w := openTimelineGet(n, window, plainTag); w.Code != http.StatusNotModified {
		t.Fatalf("a plain request changed when the open file rotated: %d", w.Code)
	}
	after := openTimelineGet(n, window+"&include_open=1", openTag)
	if after.Code != http.StatusOK || after.Header().Get("ETag") == openTag {
		t.Fatalf("rotation was not noticed: %d ETag %q", after.Code, after.Header().Get("ETag"))
	}
	secondEntry := decodeTimeline(t, after)
	if len(secondEntry) != 1 || secondEntry[0].OpenID == firstEntry[0].OpenID || secondEntry[0].OpenGeneration <= firstEntry[0].OpenGeneration {
		t.Fatalf("entry after rotation: %+v then %+v", firstEntry, secondEntry)
	}

	// The session ends: the entry goes away.
	rotatedTag := after.Header().Get("ETag")
	openRecordings.end("tletag", "Front_tletag")
	gone := openTimelineGet(n, window+"&include_open=1", rotatedTag)
	if gone.Code != http.StatusOK || len(decodeTimeline(t, gone)) != 0 {
		t.Fatalf("after the session ended: %d %s", gone.Code, gone.Body.String())
	}
}
