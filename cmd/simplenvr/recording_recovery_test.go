package main

import (
	"bytes"
	"context"
	"errors"
	"html/template"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestPruneResumesAfterTheDeletedSpaceIsUsedAgain(t *testing.T) {
	f := newPruneFixture(t, "a")
	for _, day := range []string{"20261101", "20261102", "20261103"} {
		f.file("a", day+"/s.mp4")
		if err := os.Truncate(f.path("a", day+"/s.mp4"), 5<<20); err != nil {
			t.Fatal(err)
		}
	}
	f.p.runPass(t.Context()) // deletes 5 MiB, the filesystem frees nothing
	f.mustBeGone("a", "20261101")
	f.fs.setAvailable(95<<20 + 1)
	f.p.runPass(t.Context())
	f.mustExist("a", "20261102/s.mp4")
	f.fs.setAvailable(95 << 20)
	f.p.runPass(t.Context())
	f.mustBeGone("a", "20261102")
	f.mustExist("a", "20261103/s.mp4")
}

func TestPruneLetsRecordersPublishBetweenCameras(t *testing.T) {
	f := newPruneFixture(t, "a", "b")
	f.threeDays("a")
	f.threeDays("b")
	var published atomic.Bool
	done := make(chan struct{})
	f.hook = func(string) {
		if f.exists("a", "20261101/seg2.mp4") && f.exists("a", "20261101/seg1.mp4") {
			go func() {
				defer close(done)
				lease, err := recordingMediaOwnership.acquire(context.Background())
				if err == nil {
					published.Store(f.exists("b", "20261101/seg1.mp4"))
					lease.release()
				}
			}()
			waitFor(t, func() bool { return recordingMediaOwnership.waiting.Load() == 1 }, "a recorder to wait for the lease")
		}
	}
	f.p.runPass(t.Context())
	<-done
	if !published.Load() {
		t.Fatal("the recorder had to wait for every camera")
	}
	f.mustBeGone("b", "20261101")
}

func TestCleanupWorksPastFourHundredDays(t *testing.T) {
	f := newPruneFixture(t, "a")
	dir, start := f.path("a", "."), time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	for d := 0; d <= maxStampedScanDays+100; d++ {
		at := start.AddDate(0, 0, d)
		f.file("a", stampedDayName(at)+"/"+stampedFileName(at, at.Add(time.Minute), "x"))
	}
	f.p.runPass(t.Context())
	f.mustBeGone("a", "20250101")
	if total, err := computeDiskUsage(t.Context(), nil, dir, nil); err != nil || total != maxStampedScanDays+100 {
		t.Fatal(total, err)
	}
	if steps, err := deleteAllPublishedSteps(dir); err != nil || len(steps) != maxStampedScanDays+101 {
		t.Fatal(len(steps), err)
	}
	lease := publishedEngineLease(t)
	result, err := deleteExpiredPublishedLeasedAt(t.Context(), lease, dir, start.AddDate(0, 0, 450), publishedEngineGuard, nil)
	if err != nil || result.Count != 449 {
		t.Fatal(result, err)
	}
	if err := removeCameraDirectory(t.Context(), dir, deletionGuard); err != nil {
		t.Fatal(err)
	}
}

func TestPublisherRetriesAfterTheNextFile(t *testing.T) {
	calls := map[string]int{}
	order := make(chan string, 32)
	p := newContinuousSegmentPublisher(4, func(s continuousSegment) error {
		calls[s.Path]++
		order <- s.Path
		if s.Path == "damaged" || s.Path == "late" && calls[s.Path] == 1 {
			return errors.New("not published")
		}
		return nil
	}, nil)
	next := func(want ...string) {
		t.Helper()
		for _, w := range want {
			select {
			case got := <-order:
				if got != w {
					t.Fatalf("published %q, want %q", got, w)
				}
			case <-time.After(3 * time.Second):
				t.Fatalf("%q was not tried", w)
			}
		}
	}
	p.submit(continuousSegment{Path: "late"})
	next("late")
	p.submit(continuousSegment{Path: "damaged"})
	next("damaged")
	p.submit(continuousSegment{Path: "good"})
	next("good", "late", "damaged")
	// "damaged" was tried twice by now.
	for i := range 10 {
		p.submit(continuousSegment{Path: "good"})
		next("good")
		if i < continuousPublishAttempts-2 {
			next("damaged")
		}
	}
	p.close()
	if calls["late"] != 2 || calls["damaged"] != continuousPublishAttempts {
		t.Fatal(calls)
	}
}

func TestPublicationWaitsWhileRecordingAndStopsSoonAfter(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	out, done := publicationContext(ctx)
	defer done()
	if deadline, ok := out.Deadline(); !ok || time.Until(deadline) < recordingPublicationPatience-time.Minute {
		t.Fatal(deadline, ok)
	}
	cancel()
	start := time.Now()
	select {
	case <-out.Done():
	case <-time.After(recordingFinalizeGrace + 5*time.Second):
		t.Fatal("a stopped recorder kept waiting")
	}
	if time.Since(start) < recordingFinalizeGrace-time.Second {
		t.Fatal("a stopped recorder gave up at once")
	}
}

func TestCameraRefusedAtStartupIsShownAndRetried(t *testing.T) {
	for _, mode := range []RecordingMode{ModeContinuous, ModeEventBased} {
		n := &NVR{cameras: map[string]*Camera{}, cameraOrder: []string{"a"}}
		cam := &Camera{ID: "a", Name: "a", RecordDir: filepath.Join(t.TempDir(), "a"), IsRecording: true, RecordingMode: mode}
		n.cameras["a"] = cam
		started := make(chan struct{})
		full := true
		resume := func() error {
			return n.resumeRecordingsWithAdmission(func(ctx context.Context, cam *Camera, _ RecordingMode) {
				defer cam.recordWG.Done()
				close(started)
				<-ctx.Done()
			}, func(string) error {
				if full {
					return errStorageReserve
				}
				return nil
			})
		}
		if err := resume(); !errors.Is(err, errStorageReserve) {
			t.Fatal(err)
		}
		notice := func() continuousRecordingNotice {
			n.mu.RLock()
			defer n.mu.RUnlock()
			return recordingNoticeLocked(cam)
		}
		page := template.Must(template.ParseFiles("web/templates/cameras.html"))
		type view struct {
			ID, Name, RTSPUrl, RecordDir string
			IsRecording                  bool
			RecordingMode                RecordingMode
			RetentionDisplay             int
			ModeDisplay, DiskUsage       string
			RecordingHealth              continuousRecordingNotice
		}
		var html bytes.Buffer
		if err := page.ExecuteTemplate(&html, "cameras.html", []view{{ID: "a", IsRecording: true, RecordingMode: mode, RecordingHealth: notice()}}); err != nil || !strings.Contains(html.String(), "free space is below") {
			t.Fatal("the camera list does not say why the camera is not recording", err)
		}
		b := newESPHomeBackend(n)
		if !b.States()[esphomeObjectID("a", "problem")].On {
			t.Fatal("the problem sensor is off")
		}
		waits := 0
		retryRefusedRecordings(t.Context(), resume, func(context.Context) bool {
			waits++
			full = waits < 3
			return waits < 10
		})
		<-started
		if waits != 3 || notice().Code != "" {
			t.Fatal(waits, notice())
		}
		stopManagedCamera(n, cam)
	}
}

func TestCameraStoppedWhileRefusedStaysStopped(t *testing.T) {
	n := &NVR{cameras: map[string]*Camera{}}
	cam := &Camera{ID: "a", RecordDir: t.TempDir(), IsRecording: true, RecordingMode: ModeContinuous}
	n.cameras["a"] = cam
	worker := func(_ context.Context, cam *Camera, _ RecordingMode) {
		t.Error("a stopped camera was started")
		cam.recordWG.Done()
	}
	if n.resumeRecordingsWithAdmission(worker, func(string) error { return errStorageUnavailable }) == nil {
		t.Fatal("not refused")
	}
	if err := n.transitionRecordingWithAdmission("a", "stop", "", worker, func(string) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if err := n.resumeRecordingsWithAdmission(worker, func(string) error { return nil }); err != nil || cam.startRefused != nil || cam.IsRecording {
		t.Fatal(err, cam.startRefused, cam.IsRecording)
	}
}
