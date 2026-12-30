package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"
)

func resStatTestEnable(t *testing.T) *resStatCounterSet {
	t.Helper()
	c := resStatEnableCounters()
	t.Cleanup(resStatDisableCounters)
	return c
}

func TestResStatHooksAreNoOpsWhenOff(t *testing.T) {
	resStatDisableCounters()
	goroutines := runtime.NumGoroutine()
	cam := &Camera{ID: "cam1"}
	failure := errors.New("boom")
	allocs := testing.AllocsPerRun(200, func() {
		token := resStatPublishBegin("/nonexistent/file.mp4.tmp")
		resStatPublishEnd(token, nil)
		resStatPublishEnd(token, failure)
		resStatQueueDepth(3)
		resStatQueueRefused()
		resStatPruned(2, 4096)
		resStatRecorderAttemptFailed(cam, failure)
	})
	if allocs != 0 {
		t.Fatalf("hooks allocated %v times per run while statistics are off", allocs)
	}
	if resStatCounters.Load() != nil {
		t.Fatal("a hook turned the counters on")
	}
	// Fewer is fine: one left over from an earlier test can end meanwhile.
	if got := runtime.NumGoroutine(); got > goroutines {
		t.Fatalf("goroutines went from %d to %d", goroutines, got)
	}
}

func TestResStatTimedHandlerOff(t *testing.T) {
	resStatDisableCounters()
	called := false
	h := resStatTimedHandler(resStatHTTPTimeline, func(w http.ResponseWriter, r *http.Request) {
		called = true
		w.WriteHeader(http.StatusNoContent)
	})
	rec := httptest.NewRecorder()
	h(rec, httptest.NewRequest(http.MethodGet, "/api/timeline/recordings", nil))
	if !called || rec.Code != http.StatusNoContent {
		t.Fatalf("handler not passed through: called=%v code=%d", called, rec.Code)
	}
	if resStatCounters.Load() != nil {
		t.Fatal("the wrapper turned the counters on")
	}
}

func TestResStatTimedHandlerOn(t *testing.T) {
	c := resStatTestEnable(t)
	h := resStatTimedHandler(resStatHTTPTimeline, func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(5 * time.Millisecond)
		w.WriteHeader(http.StatusNoContent)
	})
	for i := 0; i < 3; i++ {
		h(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/api/timeline/recordings", nil))
	}
	snap := c.drain()
	if snap.Timeline.Count != 3 || snap.Timeline.P50 < 5*time.Millisecond || snap.Timeline.Max < 5*time.Millisecond || snap.Export.Count != 0 {
		t.Fatalf("timeline timings wrong: %+v", snap)
	}
}

func TestResStatTimedExportPlan(t *testing.T) {
	if resStatTimedExportPlan(nil) != nil {
		t.Fatal("a nil planner must stay nil")
	}

	resStatDisableCounters()
	want := errors.New("plan failed")
	plan := resStatTimedExportPlan(func(context.Context, exportCreateRequest) (exportJobRenderer, error) { return nil, want })
	if _, err := plan(context.Background(), exportCreateRequest{}); err != want {
		t.Fatalf("off: got %v, want the planner's error", err)
	}

	c := resStatTestEnable(t)
	if _, err := plan(context.Background(), exportCreateRequest{}); err != want {
		t.Fatalf("on: got %v, want the planner's error", err)
	}
	if snap := c.drain(); snap.Export.Count != 1 || snap.Timeline.Count != 0 {
		t.Fatalf("export planning not timed once: %+v", snap)
	}
}

func TestResStatPublishCounters(t *testing.T) {
	c := resStatTestEnable(t)
	path := filepath.Join(t.TempDir(), "a.mp4.tmp")
	if err := os.WriteFile(path, make([]byte, 1000), 0o644); err != nil {
		t.Fatal(err)
	}
	resStatPublishEnd(resStatPublishBegin(path), nil)
	resStatPublishEnd(resStatPublishBegin(path), errors.New("validation failed"))
	resStatPublishEnd(resStatPublishToken{}, nil)

	snap := c.drain()
	if snap.PubCount != 1 || snap.PubBytes != 1000 || snap.PubFailed != 1 || snap.PubTiming.Count != 2 {
		t.Fatalf("got %+v, want 1 published of 1000 bytes, 1 failed, 2 timed (a failure adds no bytes, an empty token adds nothing)", snap)
	}
	if again := c.drain(); again.PubCount != 0 || again.PubBytes != 0 || again.PubFailed != 0 || again.PubTiming.Count != 0 {
		t.Fatalf("drain did not start a new interval: %+v", again)
	}

	// A file that cannot be read still counts as published, with 0 bytes.
	resStatPublishEnd(resStatPublishBegin(filepath.Join(t.TempDir(), "missing.mp4.tmp")), nil)
	if snap := c.drain(); snap.PubCount != 1 || snap.PubBytes != 0 {
		t.Fatalf("missing file: %+v", snap)
	}
}

func TestResStatCountersConcurrent(t *testing.T) {
	c := resStatTestEnable(t)
	const workers, rounds = 8, 1000
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			cam := &Camera{ID: "cam" + string(rune('a'+w))}
			for i := 0; i < rounds; i++ {
				resStatPublishEnd(resStatPublishToken{started: time.Now(), bytes: 10}, nil)
				resStatQueueDepth(i % 50)
				resStatQueueRefused()
				resStatPruned(1, 10)
				resStatRecorderAttemptFailed(cam, errors.New("x"))
			}
		}(w)
	}
	wg.Wait()

	snap := c.drain()
	total := uint64(workers * rounds)
	if snap.PubCount != total || snap.PubBytes != total*10 || snap.PubTiming.Count != total {
		t.Errorf("publish counters: %+v", snap)
	}
	if snap.QueueRefused != total || snap.QueueMax != 49 {
		t.Errorf("queue counters: refused %d, max %d", snap.QueueRefused, snap.QueueMax)
	}
	if snap.PrunedFiles != total || snap.PrunedBytes != total*10 {
		t.Errorf("pruned counters: %d files, %d bytes", snap.PrunedFiles, snap.PrunedBytes)
	}
	if snap.RecorderRestarts != total || len(snap.RestartsByCamera) != workers {
		t.Errorf("restart counters: %d total, %d cameras", snap.RecorderRestarts, len(snap.RestartsByCamera))
	}
	if snap.WatchdogStalls != 0 {
		t.Errorf("a plain error counted as a stall: %d", snap.WatchdogStalls)
	}
}

func TestResStatPercentile(t *testing.T) {
	twenty := make([]time.Duration, 20)
	for i := range twenty {
		twenty[i] = time.Duration(i+1) * time.Millisecond
	}
	for _, tc := range []struct {
		name   string
		sorted []time.Duration
		p      int
		want   time.Duration
	}{
		{"p50 of 20", twenty, 50, 10 * time.Millisecond},
		{"p95 of 20", twenty, 95, 19 * time.Millisecond},
		{"p100 of 20", twenty, 100, 20 * time.Millisecond},
		{"p50 of 1", []time.Duration{7 * time.Millisecond}, 50, 7 * time.Millisecond},
		{"p95 of 1", []time.Duration{7 * time.Millisecond}, 95, 7 * time.Millisecond},
		{"empty", nil, 95, 0},
	} {
		if got := resStatPercentile(tc.sorted, tc.p); got != tc.want {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestResStatTimings(t *testing.T) {
	var timings resStatTimings
	for i := 100; i >= 1; i-- {
		timings.add(time.Duration(i) * time.Millisecond)
	}
	got := timings.drain()
	want := resStatTimingSummary{Count: 100, P50: 50 * time.Millisecond, P95: 95 * time.Millisecond, Max: 100 * time.Millisecond}
	if got != want {
		t.Fatalf("got %+v, want %+v (input was added in descending order)", got, want)
	}
	if empty := timings.drain(); empty != (resStatTimingSummary{}) {
		t.Fatalf("second drain: %+v", empty)
	}
}

func TestResStatTimingsKeepOnlyTheLastWindow(t *testing.T) {
	var timings resStatTimings
	for i := 1; i <= resStatTimingWindow+100; i++ {
		timings.add(time.Duration(i) * time.Millisecond)
	}
	got := timings.drain()
	// 612 durations were added and the last 512 (101 ms to 612 ms) are kept for percentiles. Count and max are exact.
	want := resStatTimingSummary{Count: 612, P50: 356 * time.Millisecond, P95: 587 * time.Millisecond, Max: 612 * time.Millisecond}
	if got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestResStatQueueHooks(t *testing.T) {
	c := resStatTestEnable(t)
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	p := newContinuousSegmentPublisher(2, func(continuousSegment) error {
		select {
		case started <- struct{}{}:
		default:
		}
		<-release
		return nil
	}, nil)
	if !p.submit(continuousSegment{}) {
		t.Fatal("first segment refused")
	}
	<-started
	if !p.submit(continuousSegment{}) || !p.submit(continuousSegment{}) {
		t.Fatal("two segments should fit in a queue of 2 while one is being published")
	}
	if p.submit(continuousSegment{}) {
		t.Fatal("a full queue must refuse")
	}
	close(release)
	p.close()

	snap := c.drain()
	if snap.QueueRefused != 1 || snap.QueueMax != 2 {
		t.Fatalf("got refused %d, max depth %d, want 1 and 2", snap.QueueRefused, snap.QueueMax)
	}
}

func TestResStatRecorderFailureHook(t *testing.T) {
	c := resStatTestEnable(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cam := &Camera{ID: "cam7"}
	attempts := 0
	attempt := func(context.Context, *Camera, int) error {
		attempts++
		switch attempts {
		case 1:
			return &continuousRecordingError{notice: continuousRecordingNotice{Code: "recording_timeout", Message: "stalled"}}
		case 2:
			return errors.New("ffmpeg exited")
		}
		cancel()
		return nil
	}
	runContinuousRecorder(ctx, cam, attempt, func(context.Context) bool { return true })

	if attempts != 3 {
		t.Fatalf("recorder made %d attempts, want 3", attempts)
	}
	snap := c.drain()
	if snap.RecorderRestarts != 2 || snap.WatchdogStalls != 1 || snap.RestartsByCamera["cam7"] != 2 {
		t.Fatalf("got %+v, want 2 restarts of cam7 and 1 stall", snap)
	}
}
