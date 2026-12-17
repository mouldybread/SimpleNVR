package main

import (
	"context"
	"errors"
	"net/http"
	"os"
	"sort"
	"sync"
	"sync/atomic"
	"time"
)

// Statistics counters and the hooks that feed them (docs/specs/instrumentation.md, ST2).
//
// All counters live in one resStatCounterSet reached through resStatCounters. While statistics are off the
// pointer is nil, and every hook below returns after one atomic load: no lock, no allocation, no goroutine and
// no file access. Nothing here can block or fail the caller. Nothing in this file starts a goroutine or writes a
// file; the sampler (ST3) turns on the counters and reads them with drain once per interval.

// resStatCounters is nil when statistics are off.
var resStatCounters atomic.Pointer[resStatCounterSet]

// resStatEnableCounters starts counting into a new set and returns it.
func resStatEnableCounters() *resStatCounterSet {
	c := &resStatCounterSet{}
	resStatCounters.Store(c)
	return c
}

// resStatDisableCounters stops counting. Hooks that already hold the old set add to it harmlessly.
func resStatDisableCounters() { resStatCounters.Store(nil) }

type resStatHTTPKind int

const (
	resStatHTTPTimeline resStatHTTPKind = iota
	resStatHTTPExport
)

const resStatHTTPKindCount = 2

// resStatTimingWindow is how many of the most recent durations are kept for percentiles within one interval.
// The count and the maximum are exact; the percentiles cover the last resStatTimingWindow durations.
const resStatTimingWindow = 512

// resStatTimings collects durations for one interval. A timing is added at most a few times a second (one
// publish every few minutes, plus requests from people), so a mutex is cheap.
type resStatTimings struct {
	mu      sync.Mutex
	samples []time.Duration
	next    int
	count   uint64
	max     time.Duration
}

type resStatTimingSummary struct {
	Count uint64
	P50   time.Duration
	P95   time.Duration
	Max   time.Duration
}

func (t *resStatTimings) add(d time.Duration) {
	t.mu.Lock()
	if len(t.samples) < resStatTimingWindow {
		t.samples = append(t.samples, d)
	} else {
		t.samples[t.next] = d
		t.next = (t.next + 1) % resStatTimingWindow
	}
	t.count++
	if d > t.max {
		t.max = d
	}
	t.mu.Unlock()
}

// drain returns the summary of what was added since the last drain and starts a new interval.
func (t *resStatTimings) drain() resStatTimingSummary {
	t.mu.Lock()
	samples := append([]time.Duration(nil), t.samples...)
	out := resStatTimingSummary{Count: t.count, Max: t.max}
	t.samples = t.samples[:0]
	t.next = 0
	t.count = 0
	t.max = 0
	t.mu.Unlock()
	if len(samples) == 0 {
		return out
	}
	sort.Slice(samples, func(i, j int) bool { return samples[i] < samples[j] })
	out.P50 = resStatPercentile(samples, 50)
	out.P95 = resStatPercentile(samples, 95)
	return out
}

// resStatPercentile is the nearest-rank percentile of an ascending slice: for 20 values the 95th percentile is
// the 19th. An empty slice gives 0.
func resStatPercentile(sorted []time.Duration, p int) time.Duration {
	if len(sorted) == 0 {
		return 0
	}
	rank := (p*len(sorted) + 99) / 100
	if rank < 1 {
		rank = 1
	}
	if rank > len(sorted) {
		rank = len(sorted)
	}
	return sorted[rank-1]
}

type resStatCounterSet struct {
	pubCount         atomic.Uint64
	pubBytes         atomic.Uint64
	pubFailed        atomic.Uint64
	queueRefused     atomic.Uint64
	queueMax         atomic.Int64
	prunedFiles      atomic.Uint64
	prunedBytes      atomic.Uint64
	recorderRestarts atomic.Uint64
	watchdogStalls   atomic.Uint64

	publish  resStatTimings
	requests [resStatHTTPKindCount]resStatTimings

	mu               sync.Mutex
	restartsByCamera map[string]uint64
}

// resStatCounterSnapshot is what one interval added. Every field is a change since the previous drain.
type resStatCounterSnapshot struct {
	PubCount         uint64
	PubBytes         uint64
	PubFailed        uint64
	PubTiming        resStatTimingSummary
	QueueRefused     uint64
	QueueMax         int64
	PrunedFiles      uint64
	PrunedBytes      uint64
	RecorderRestarts uint64
	WatchdogStalls   uint64
	RestartsByCamera map[string]uint64
	Timeline         resStatTimingSummary
	Export           resStatTimingSummary
}

// drain returns what was counted since the last drain and starts a new interval. Counters are read one at a
// time, so an event that lands during a drain is counted in this interval or the next, never lost.
func (c *resStatCounterSet) drain() resStatCounterSnapshot {
	c.mu.Lock()
	byCamera := c.restartsByCamera
	c.restartsByCamera = nil
	c.mu.Unlock()
	return resStatCounterSnapshot{
		PubCount:         c.pubCount.Swap(0),
		PubBytes:         c.pubBytes.Swap(0),
		PubFailed:        c.pubFailed.Swap(0),
		PubTiming:        c.publish.drain(),
		QueueRefused:     c.queueRefused.Swap(0),
		QueueMax:         c.queueMax.Swap(0),
		PrunedFiles:      c.prunedFiles.Swap(0),
		PrunedBytes:      c.prunedBytes.Swap(0),
		RecorderRestarts: c.recorderRestarts.Swap(0),
		WatchdogStalls:   c.watchdogStalls.Swap(0),
		RestartsByCamera: byCamera,
		Timeline:         c.requests[resStatHTTPTimeline].drain(),
		Export:           c.requests[resStatHTTPExport].drain(),
	}
}

// resStatPublishToken carries the start of one publish from resStatPublishBegin to resStatPublishEnd. It is the
// zero value while statistics are off.
type resStatPublishToken struct {
	started time.Time
	bytes   int64
}

// resStatPublishBegin reads the size of the file about to be published, which is gone after the rename, and
// starts the clock. A failed stat leaves the size at 0.
func resStatPublishBegin(path string) resStatPublishToken {
	if resStatCounters.Load() == nil {
		return resStatPublishToken{}
	}
	var size int64
	if info, err := os.Stat(path); err == nil {
		size = info.Size()
	}
	return resStatPublishToken{started: time.Now(), bytes: size}
}

// resStatPublishEnd records one finished publish: its duration always, its bytes only when it succeeded.
func resStatPublishEnd(token resStatPublishToken, err error) {
	if token.started.IsZero() {
		return
	}
	c := resStatCounters.Load()
	if c == nil {
		return
	}
	c.publish.add(time.Since(token.started))
	if err != nil {
		c.pubFailed.Add(1)
		return
	}
	c.pubCount.Add(1)
	if token.bytes > 0 {
		c.pubBytes.Add(uint64(token.bytes))
	}
}

// resStatQueueDepth records the number of segments waiting after one was queued; the interval keeps the highest.
func resStatQueueDepth(depth int) {
	c := resStatCounters.Load()
	if c == nil {
		return
	}
	for {
		old := c.queueMax.Load()
		if int64(depth) <= old || c.queueMax.CompareAndSwap(old, int64(depth)) {
			return
		}
	}
}

// resStatQueueRefused counts a segment that was turned away because the publish queue was full.
func resStatQueueRefused() {
	if c := resStatCounters.Load(); c != nil {
		c.queueRefused.Add(1)
	}
}

// resStatPruned counts recordings removed by the filesystem pruner.
func resStatPruned(files int, bytes int64) {
	c := resStatCounters.Load()
	if c == nil {
		return
	}
	if files > 0 {
		c.prunedFiles.Add(uint64(files))
	}
	if bytes > 0 {
		c.prunedBytes.Add(uint64(bytes))
	}
}

// resStatRecorderAttemptFailed counts one failed recorder attempt, which is followed by a restart, against the
// camera. A failure the recorder classifies as recording_timeout is the watchdog killing a hung FFmpeg, and is
// also counted as a stall.
func resStatRecorderAttemptFailed(cam *Camera, err error) {
	c := resStatCounters.Load()
	if c == nil {
		return
	}
	c.recorderRestarts.Add(1)
	if cam != nil {
		c.mu.Lock()
		if c.restartsByCamera == nil {
			c.restartsByCamera = make(map[string]uint64)
		}
		c.restartsByCamera[cam.ID]++
		c.mu.Unlock()
	}
	var failure *continuousRecordingError
	if errors.As(err, &failure) && failure.notice.Code == "recording_timeout" {
		c.watchdogStalls.Add(1)
	}
}

// resStatTimedHandler times a handler. While statistics are off it calls the handler directly.
func resStatTimedHandler(kind resStatHTTPKind, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c := resStatCounters.Load()
		if c == nil {
			next(w, r)
			return
		}
		started := time.Now()
		defer func() { c.requests[kind].add(time.Since(started)) }()
		next(w, r)
	}
}

// resStatTimedExportPlan times the planning step of a prepared export, which scans the recording folders. A nil
// planner stays nil, so an installation without export scratch storage behaves as before.
func resStatTimedExportPlan(next exportHTTPPlanner) exportHTTPPlanner {
	if next == nil {
		return nil
	}
	return func(ctx context.Context, req exportCreateRequest) (exportJobRenderer, error) {
		c := resStatCounters.Load()
		if c == nil {
			return next(ctx, req)
		}
		started := time.Now()
		render, err := next(ctx, req)
		c.requests[resStatHTTPExport].add(time.Since(started))
		return render, err
	}
}
