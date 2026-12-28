package main

import (
	"bytes"
	"context"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// leftoverFixture publishes a real event and leaves its working files behind, as
// every version before the cleanup did.
func leftoverFixture(t *testing.T, ffmpeg, pre, capture string) (bm *BufferManager, set, clip string) {
	t.Helper()
	bm = bufferFixture(t)
	bm.camera.RTSPUrl = "rtsp://camera.invalid/stream"
	bin := t.TempDir()
	shim := fmt.Sprintf("#!/bin/sh\ncase \"$*\" in\n*rtsp://*) cat '%s' > /proc/self/fd/3 ;;\n*) exec '%s' \"$@\" ;;\nesac\n", capture, ffmpeg)
	if err := os.WriteFile(filepath.Join(bin, "ffmpeg"), []byte(shim), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	data, err := os.ReadFile(pre)
	if err != nil {
		t.Fatal(err)
	}
	ring := filepath.Join(bm.camera.RecordDir, "ring.mp4")
	if err := os.WriteFile(ring, data, 0600); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	bm.registerCompleted(ring, now.Add(-2*time.Second), now)
	event := bufferTestEvent("leftover")
	event.Duration = 2
	if err := bm.TriggerEvent(event); err != nil {
		t.Fatal(err)
	}
	job := <-bm.eventChan
	bm.handleEvent(job)
	job.clipComplete = false
	bm.releaseJob(job)
	clips, err := filepath.Glob(filepath.Join(bm.camera.RecordDir, "*", "*.mp4"))
	if err != nil || len(clips) != 1 {
		t.Fatalf("published clips %v: %v", clips, err)
	}
	if _, err := os.Stat(filepath.Join(job.dir, "event.mp4")); err != nil {
		t.Fatal("fixture has no working files", err)
	}
	return bm, job.dir, clips[0]
}

func TestOldEventWorkingFilesAreDeletedOnlyWithACompleteClip(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg unavailable")
	}
	media := t.TempDir()
	pre, capture := filepath.Join(media, "pre.mp4"), filepath.Join(media, "capture.mp4")
	for path, seed := range map[string]string{pre: "1", capture: "2"} {
		bridgeFFmpeg(t, ffmpeg, "-f", "lavfi", "-i", "testsrc2=size=160x120:rate=10:duration=2", "-vf", "hue=h="+seed+"0", "-c:v", "libx264", "-preset", "ultrafast", "-pix_fmt", "yuv420p", path)
	}
	must := func(t *testing.T, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	replaceIn := func(old, new string) func(*testing.T, *NVR, string, string) {
		return func(t *testing.T, _ *NVR, set, _ string) {
			path := filepath.Join(set, ownedCheckpointName)
			data, err := os.ReadFile(path)
			must(t, err)
			if !bytes.Contains(data, []byte(old)) {
				t.Fatalf("manifest has no %s", old)
			}
			must(t, os.WriteFile(path, bytes.Replace(data, []byte(old), []byte(new), 1), 0600))
		}
	}
	for _, tc := range []struct {
		name      string
		change    func(t *testing.T, n *NVR, set, clip string)
		deleted   bool
		clipGone  bool // from its usual place
		recovered bool
		logged    string
	}{
		{name: "complete clip", deleted: true, logged: "deleted 1 "},
		{name: "clip deleted", deleted: true, clipGone: true, logged: "1 of them because their clip was already deleted", change: func(t *testing.T, _ *NVR, _, clip string) { must(t, os.Remove(clip)) }},
		{name: "day folder deleted", deleted: true, clipGone: true, logged: "1 of them because their clip was already deleted", change: func(t *testing.T, _ *NVR, _, clip string) { must(t, os.RemoveAll(filepath.Dir(clip))) }},
		{name: "clip deleted but unknown file", logged: "1 that could not be verified", change: func(t *testing.T, _ *NVR, set, clip string) {
			must(t, os.Remove(clip))
			must(t, os.WriteFile(filepath.Join(set, "note.txt"), []byte("not ours"), 0600))
		}},
		{name: "clip deleted but publication unfinished", recovered: true, logged: "published 1 interrupted events", change: func(t *testing.T, n *NVR, set, clip string) {
			must(t, os.Remove(clip))
			replaceIn(`"state":"published"`, `"state":"publishing"`)(t, n, set, clip)
		}},
		{name: "clip in the camera folder", deleted: true, clipGone: true, logged: "0 of them because", change: func(t *testing.T, _ *NVR, _, clip string) {
			must(t, os.Rename(clip, filepath.Join(filepath.Dir(filepath.Dir(clip)), filepath.Base(clip))))
		}},
		{name: "clip replaced by a link", logged: "1 that could not be verified", change: func(t *testing.T, _ *NVR, _, clip string) {
			must(t, os.Remove(clip))
			must(t, os.Symlink("/nonexistent", clip))
		}},
		{name: "clip lacks footage", logged: "1 whose clip lacks footage", change: func(t *testing.T, _ *NVR, set, clip string) {
			data, err := os.ReadFile(filepath.Join(set, "event.mp4"))
			must(t, err)
			must(t, os.WriteFile(clip, data, 0600))
		}},
		{name: "never published", logged: "kept 1 without a complete clip", change: func(t *testing.T, _ *NVR, set, _ string) {
			must(t, os.Remove(filepath.Join(set, ownedCheckpointName)))
		}},
		{name: "unknown file", logged: "1 that could not be verified", change: func(t *testing.T, _ *NVR, set, _ string) {
			must(t, os.WriteFile(filepath.Join(set, "note.txt"), []byte("not ours"), 0600))
		}},
		{name: "other camera", logged: "1 that could not be verified", change: replaceIn(`"camera_id":"test"`, `"camera_id":"else"`)},
		{name: "changed join plan", logged: "1 that could not be verified", change: func(t *testing.T, _ *NVR, set, _ string) {
			must(t, os.WriteFile(filepath.Join(set, "concat.txt"), []byte("file 'event.mp4'\nfile 'pre_000.mp4'\n"), 0600))
		}},
		{name: "input is a link", logged: "1 that could not be verified", change: func(t *testing.T, _ *NVR, set, _ string) {
			must(t, os.Remove(filepath.Join(set, "event.mp4")))
			must(t, os.Symlink(capture, filepath.Join(set, "event.mp4")))
		}},
		{name: "camera removed meanwhile", logged: "1 that could not be verified", change: func(_ *testing.T, n *NVR, _, _ string) { delete(n.cameras, "test") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bm, set, clip := leftoverFixture(t, ffmpeg, pre, capture)
			n := &NVR{cameras: map[string]*Camera{"test": bm.camera}}
			list := listEventLeftovers(n)
			if len(list) != 1 || len(list[0].sets) != 1 {
				t.Fatalf("leftovers not found: %+v", list)
			}
			if tc.change != nil {
				tc.change(t, n, set, clip)
			}
			before, _ := os.ReadDir(set)
			var logged bytes.Buffer
			log.SetOutput(&logged)
			cleanEventLeftovers(context.Background(), n, list, 0, 0)
			log.SetOutput(os.Stderr)
			if !strings.Contains(logged.String(), tc.logged) {
				t.Errorf("log lacks %q:\n%s", tc.logged, logged.String())
			}
			after, err := os.ReadDir(set)
			if tc.deleted {
				if !os.IsNotExist(err) {
					t.Fatalf("working files remain: %v\n%s", err, logged.String())
				}
				if tc.clipGone {
					return
				}
				if n, err := countMediaFrames(context.Background(), clip); err != nil || n.video != 40 {
					t.Fatalf("clip damaged: %+v %v", n, err)
				}
			} else if err != nil || len(after) != len(before) {
				t.Fatalf("%d of %d files remain: %v", len(after), len(before), err)
			}
			if clips, _ := filepath.Glob(filepath.Join(filepath.Dir(clip), "*_partial.mp4")); (len(clips) == 1) != tc.recovered {
				t.Fatalf("partial clips: %v", clips)
			}
			if len(recordingMediaOwnership.token) != 0 {
				t.Fatal("media lease kept")
			}
		})
	}
}

func TestOldEventCleanupLeavesNewSetsAlone(t *testing.T) {
	bm := bufferFixture(t)
	n := &NVR{cameras: map[string]*Camera{"test": bm.camera}}
	if got := listEventLeftovers(n); len(got) != 0 {
		t.Fatalf("empty camera listed: %+v", got)
	}
	temp := filepath.Join(bm.camera.RecordDir, "temp")
	for _, name := range []string{"event-old", "other"} {
		if err := os.MkdirAll(filepath.Join(temp, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(t.TempDir(), filepath.Join(temp, "event-link")); err != nil {
		t.Fatal(err)
	}
	list := listEventLeftovers(n)
	if err := os.Mkdir(filepath.Join(temp, "event-new"), 0700); err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || len(list[0].sets) != 1 || list[0].sets[0] != "event-old" {
		t.Fatalf("wrong sets: %+v", list)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	cleanEventLeftovers(ctx, n, list, 0, 0)
	cleanEventLeftovers(context.Background(), n, list, 0, 0)
	for _, name := range []string{"event-old", "event-new", "other"} {
		if _, err := os.Stat(filepath.Join(temp, name)); err != nil {
			t.Fatal(err)
		}
	}
}

func TestConcatPlanReadsBackExactly(t *testing.T) {
	names := []string{"pre_000.mp4", "pre_001.mp4"}
	for _, join := range []*eventJoin{
		nil,
		{input: 1, cut: true, outpoint: 3.9995, duration: 4},
		{input: 1, cut: true, outpoint: 3.9995, duration: 4, trim: true, inpoint: 0.733},
		{input: 0, duration: 3.867, trim: true, inpoint: 0.6},
		{input: -1, trim: true, inpoint: 0.6},
		{noCapture: true},
	} {
		plan, err := eventConcatPlan(names, "event.mp4", join)
		if err != nil {
			t.Fatal(err)
		}
		got, err := parseEventConcatPlan(plan, names, "event.mp4")
		if err != nil || (got == nil) != (join == nil) || got != nil && *got != *join {
			t.Errorf("%+v read back as %+v, %v", join, got, err)
		}
		for _, bad := range []string{"", plan + "\n", plan + "file 'x.mp4'\n", strings.Replace(plan, "pre_001", "pre_002", 1), "option x\n" + plan, strings.TrimSuffix(plan, "\n")} {
			if _, err := parseEventConcatPlan(bad, names, "event.mp4"); err == nil {
				t.Errorf("accepted %q", bad)
			}
		}
	}
}
