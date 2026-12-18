package main

import (
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"
)

type etagFixture struct {
	n     *NVR
	cam   string
	query string
	base  time.Time
}

func newETagFixture(t *testing.T) *etagFixture {
	t.Helper()
	cam := t.TempDir()
	base := time.Date(2026, 11, 10, 0, 0, 0, 0, time.UTC)
	stampedPutFile(t, stampedDayDir(t, cam, base), base.Add(8*time.Hour), base.Add(8*time.Hour+10*time.Minute), "a", true)
	q := url.Values{"start_time": {base.Add(6 * time.Hour).Format(time.RFC3339)}, "end_time": {base.Add(18 * time.Hour).Format(time.RFC3339)}}
	return &etagFixture{n: &NVR{cameras: map[string]*Camera{"front": {ID: "front", Name: "Front", RecordDir: cam}}}, cam: cam, query: q.Encode(), base: base}
}

func (f *etagFixture) get(ifNoneMatch string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("GET", "/api/timeline/recordings?"+f.query, nil)
	if ifNoneMatch != "" {
		r.Header.Set("If-None-Match", ifNoneMatch)
	}
	w := httptest.NewRecorder()
	serveTimelineRecordings(w, r, f.n)
	return w
}

// setTimelineClock shifts the clock the validator uses. A positive offset makes
// folders created moments ago count as quiet.
func setTimelineClock(t *testing.T, offset time.Duration) {
	t.Helper()
	old := timelineClock
	timelineClock = func() time.Time { return time.Now().Add(offset) }
	t.Cleanup(func() { timelineClock = old })
}

func TestTimelineETagNotModifiedWhenUnchanged(t *testing.T) {
	setTimelineClock(t, time.Hour)
	f := newETagFixture(t)
	first := f.get("")
	etag := first.Header().Get("ETag")
	if first.Code != 200 || etag == "" {
		t.Fatalf("first request: %d etag=%q", first.Code, etag)
	}
	for _, header := range []string{etag, "W/" + etag, "*", `"other", ` + etag} {
		w := f.get(header)
		if w.Code != 304 || w.Body.Len() != 0 || w.Header().Get("ETag") != etag {
			t.Fatalf("If-None-Match %q: %d body=%d etag=%q", header, w.Code, w.Body.Len(), w.Header().Get("ETag"))
		}
	}
	if w := f.get(`"other"`); w.Code != 200 || w.Header().Get("ETag") != etag {
		t.Fatalf("non-matching validator: %d etag=%q", w.Code, w.Header().Get("ETag"))
	}
}

func TestTimelineETagChangesWithFoldersAndCameras(t *testing.T) {
	setTimelineClock(t, time.Hour)
	f := newETagFixture(t)
	day := filepath.Join(f.cam, "20261110")
	var published string
	steps := []struct {
		name   string
		mutate func()
	}{
		{"file published", func() {
			published = stampedPutFile(t, day, f.base.Add(9*time.Hour), f.base.Add(9*time.Hour+10*time.Minute), "b", true)
		}},
		{"file deleted", func() {
			if err := os.Remove(published); err != nil {
				t.Fatal(err)
			}
		}},
		{"earlier day folder appears", func() { stampedDayDir(t, f.cam, f.base.AddDate(0, 0, -1)) }},
		{"camera renamed", func() { f.n.cameras["front"].Name = "Renamed" }},
		{"camera removed", func() { delete(f.n.cameras, "front") }},
	}
	prev := f.get("").Header().Get("ETag")
	if prev == "" {
		t.Fatal("no initial ETag")
	}
	for _, step := range steps {
		time.Sleep(25 * time.Millisecond)
		step.mutate()
		changed := f.get(prev)
		etag := changed.Header().Get("ETag")
		if changed.Code != 200 || etag == "" || etag == prev {
			t.Fatalf("%s: old validator still accepted or ETag unchanged: %d old=%q new=%q", step.name, changed.Code, prev, etag)
		}
		if again := f.get(etag); again.Code != 304 {
			t.Fatalf("%s: new validator not accepted: %d", step.name, again.Code)
		}
		prev = etag
	}
}

func TestTimelineETagWithheldWhileFoldersChange(t *testing.T) {
	setTimelineClock(t, 0)
	f := newETagFixture(t)
	if w := f.get(""); w.Code != 200 || w.Header().Get("ETag") != "" {
		t.Fatalf("recent change: %d etag=%q", w.Code, w.Header().Get("ETag"))
	}
	for _, header := range []string{`"anything"`, "*"} {
		if w := f.get(header); w.Code != 200 || w.Header().Get("ETag") != "" {
			t.Fatalf("recent change with If-None-Match %q: %d etag=%q", header, w.Code, w.Header().Get("ETag"))
		}
	}
	setTimelineClock(t, 3*time.Second)
	quiet := f.get("")
	etag := quiet.Header().Get("ETag")
	if quiet.Code != 200 || etag == "" {
		t.Fatalf("after the quiet period: %d etag=%q", quiet.Code, etag)
	}
	if w := f.get(etag); w.Code != 304 {
		t.Fatalf("after the quiet period: %d", w.Code)
	}
}

func TestTimelineETagMissingCameraDirectory(t *testing.T) {
	setTimelineClock(t, time.Hour)
	f := newETagFixture(t)
	f.n.cameras["front"].RecordDir = filepath.Join(t.TempDir(), "gone")
	w := f.get("")
	etag := w.Header().Get("ETag")
	if w.Code != 200 || etag == "" {
		t.Fatalf("missing camera directory: %d etag=%q", w.Code, etag)
	}
	if again := f.get(etag); again.Code != 304 {
		t.Fatalf("missing camera directory, second request: %d", again.Code)
	}
}

func TestTimelineETagAbsentOnErrors(t *testing.T) {
	setTimelineClock(t, time.Hour)
	f := newETagFixture(t)
	for name, query := range map[string]string{
		"unknown camera": f.query + "&camera_id=nope",
		"invalid window": "start_time=bad&end_time=bad",
	} {
		r := httptest.NewRequest("GET", "/api/timeline/recordings?"+query, nil)
		w := httptest.NewRecorder()
		serveTimelineRecordings(w, r, f.n)
		if w.Code < 400 || w.Header().Get("ETag") != "" {
			t.Fatalf("%s: %d etag=%q", name, w.Code, w.Header().Get("ETag"))
		}
	}
}

func TestETagMatches(t *testing.T) {
	const etag = `"a"`
	for _, c := range []struct {
		header string
		want   bool
	}{
		{"", false},
		{`"a"`, true},
		{`W/"a"`, true},
		{`"b", "a"`, true},
		{`"b","a"`, true},
		{"*", true},
		{`"b"`, false},
		{`"a`, false},
	} {
		if got := etagMatches(c.header, etag); got != c.want {
			t.Errorf("etagMatches(%q) = %t, want %t", c.header, got, c.want)
		}
	}
}
