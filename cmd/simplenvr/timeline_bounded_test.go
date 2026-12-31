package main

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestTimelineFourBusyCameras(t *testing.T) {
	base := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	n := &NVR{cameras: map[string]*Camera{}}
	for _, id := range []string{"a", "b", "c", "d"} {
		cam := &Camera{ID: id, Name: id, RecordDir: t.TempDir()}
		n.cameras[id] = cam
		dir := stampedDayDir(t, cam.RecordDir, base)
		for i := range 5760 {
			start := base.Add(time.Duration(i) * 15 * time.Second)
			stampedPutFile(t, dir, start, start.Add(15*time.Second), "x", true)
		}
	}
	get := func(ids ...string) *httptest.ResponseRecorder {
		q := url.Values{"start_time": {base.Format(time.RFC3339)}, "end_time": {base.Add(24 * time.Hour).Format(time.RFC3339)}, "camera_id": ids}
		w := httptest.NewRecorder()
		serveTimelineRecordings(w, httptest.NewRequest("GET", "/api/timeline/recordings?"+q.Encode(), nil), n)
		return w
	}
	w := get("a", "b", "c", "d")
	if w.Code != 503 || w.Header().Get("X-Timeline-Scan-Limit") != "1" || json.Valid(w.Body.Bytes()) {
		t.Fatalf("unmarked limit: %d %v", w.Code, w.Header())
	}
	for _, ids := range [][]string{{"a", "b"}, {"c", "d"}} {
		w = get(ids...)
		var got []TimelineSegment
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil || len(got) != 11520 {
			t.Fatal(w.Code, len(got))
		}
	}
	if w = get("missing"); w.Code != 404 || w.Header().Get("X-Timeline-Scan-Limit") != "" {
		t.Fatal(w.Code, w.Header())
	}
}

func TestListEventsConditionalHistory(t *testing.T) {
	old := nvr
	defer func() { nvr = old }()
	nvr = &NVR{cameras: map[string]*Camera{"a": {ID: "a", Name: "Front", RetentionDays: 1}}}
	get := func(query, tag string, status int) string {
		t.Helper()
		req := httptest.NewRequest("GET", "/api/events/list"+query, nil)
		req.Header.Set("If-None-Match", tag)
		w := httptest.NewRecorder()
		listEventsHandler(w, req)
		next := w.Header().Get("ETag")
		if w.Code != status || next == "" || status == 304 && (next != tag || w.Body.Len() != 0) || status == 200 && (next == tag || !json.Valid(w.Body.Bytes())) {
			t.Fatal(w.Code, next, w.Body.String())
		}
		return next
	}
	tag := get("", "", 200)
	get("", tag, 304)
	save := func() error { return nil }
	add := func() {
		req := httptest.NewRequest("POST", "/api/events/trigger", strings.NewReader(`{"camera_name":"Front","label":"Motion","start_time":"2020-03-08T12:00:00Z","duration_seconds":10}`))
		w := httptest.NewRecorder()
		triggerEventHandlerWithState(w, req, nvr, save)
		if w.Code != 200 {
			t.Fatal(w.Code, w.Body.String())
		}
	}
	add()
	tag = get("", tag, 200)
	get("", tag, 304)
	get("?camera_name=Other", tag, 200)
	cleanupEventsForWithSave(context.Background(), nvr, save)
	tag = get("", tag, 200)
	add()
	tag = get("", tag, 200)
	p := filesystemPruner{n: nvr, persist: save}
	p.removePrunedEvents([]pruneDayResult{{cameraName: "Front", day: "20200308", result: publishedDeleteResult{Count: 1}}})
	get("", tag, 200)
}
