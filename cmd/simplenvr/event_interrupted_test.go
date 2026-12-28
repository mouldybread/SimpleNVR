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

// interruptedFixture triggers an event on a camera with two seconds of prebuffer.
// The shell command replaces the capture; its output is file descriptor 3.
func interruptedFixture(t *testing.T, capture string) (*BufferManager, *bufferEvent) {
	t.Helper()
	requireFFmpeg(t)
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Fatal(err)
	}
	bm := bufferFixture(t)
	bm.camera.RTSPUrl = "rtsp://camera.invalid/stream"
	media := filepath.Join(bm.camera.RecordDir, "ring.mp4")
	bridgeFFmpeg(t, ffmpeg, "-f", "lavfi", "-i", "testsrc2=size=160x120:rate=10:duration=2", "-c:v", "libx264", "-preset", "ultrafast", "-pix_fmt", "yuv420p", media)
	bin := t.TempDir()
	shim := fmt.Sprintf("#!/bin/sh\ncase \"$*\" in\n*rtsp://*) media='%s'; %s ;;\n*) exec '%s' \"$@\" ;;\nesac\n", media, capture, ffmpeg)
	if err := os.WriteFile(filepath.Join(bin, "ffmpeg"), []byte(shim), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	now := time.Now().UTC()
	bm.registerCompleted(media, now.Add(-2*time.Second), now)
	if err := bm.TriggerEvent(bufferTestEvent("interrupted")); err != nil {
		t.Fatal(err)
	}
	return bm, <-bm.eventChan
}

func assertInterruptedClip(t *testing.T, bm *BufferManager, set, label string, frames int) {
	t.Helper()
	clips, err := filepath.Glob(filepath.Join(bm.camera.RecordDir, "????????", "*.mp4"))
	if err != nil || len(clips) != 1 {
		t.Fatalf("clips %v: %v", clips, err)
	}
	name := filepath.Base(clips[0])
	if !strings.HasSuffix(name, "_"+label+"_interrupted_partial.mp4") {
		t.Errorf("clip is named %s", name)
	}
	stamp, err := parseStampedName(name)
	if err != nil {
		t.Fatal(err)
	}
	// Ten frames a second; the name has whole seconds and is rounded outwards.
	if span, want := stamp.End.Sub(stamp.Start), time.Duration(frames/10)*time.Second; span < want || span > want+2*time.Second {
		t.Errorf("name covers %v, want about %v", span, want)
	}
	if got, err := countMediaFrames(context.Background(), clips[0]); err != nil || got.video != frames {
		t.Errorf("clip has %+v, want %d frames: %v", got, frames, err)
	}
	m := recoveryContractReadback(t, bm, set)
	if m.State != "published" || !m.Partial || m.FailureCode != "" || m.OutputPublished != name {
		t.Errorf("manifest %+v", m)
	}
	if temps, _ := filepath.Glob(filepath.Join(bm.camera.RecordDir, "*.tmp")); len(temps) != 0 {
		t.Errorf("temporary files remain: %v", temps)
	}
	if len(recordingMediaOwnership.token) != 0 || len(bm.slots) != 0 {
		t.Error("lease or slot kept")
	}
}

func TestInterruptedEventIsPublishedAsPartialClip(t *testing.T) {
	for _, tc := range []struct {
		name, capture string
		stop          bool
		frames        int
	}{
		{"camera drops during the capture", `cat "$media" >&3; exit 1`, false, 40},
		{"camera never answers", `exit 1`, false, 20},
		{"capture is unreadable", `echo broken >&3; exit 1`, false, 20},
		{"recorder stops", `cat "$media" >&3; touch "$media.started"; trap 'exit 255' INT TERM; while :; do sleep 0.05; done`, true, 40},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// FFmpeg reopens the descriptor through /proc, and so does the shim.
			bm, job := interruptedFixture(t, strings.ReplaceAll(tc.capture, ">&3", "> /proc/self/fd/3"))
			if tc.stop {
				go func() {
					started := filepath.Join(bm.camera.RecordDir, "ring.mp4.started")
					for i := 0; i < 1000; i++ {
						if _, err := os.Stat(started); err == nil {
							break
						}
						time.Sleep(10 * time.Millisecond)
					}
					bm.cancel()
				}()
			}
			bm.handleEvent(job)
			bm.releaseJob(job)
			assertInterruptedClip(t, bm, job.dir, "Motion", tc.frames)
			if _, err := os.Stat(filepath.Join(job.dir, "pre_000.mp4")); err != nil {
				t.Error("working files are not kept", err)
			}
		})
	}
}

func TestEventInterruptedByACrashIsPublishedOnce(t *testing.T) {
	for _, tc := range []struct {
		name    string
		state   string
		events  bool
		label   string
		prepare func(t *testing.T, bm *BufferManager, set string)
	}{
		{name: "during the capture", state: "capturing", events: true, label: "Motion", prepare: func(t *testing.T, _ *BufferManager, set string) {
			if err := os.WriteFile(filepath.Join(set, "event.mp4"), bytes.Repeat([]byte("x"), 5000), 0o600); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "during the assembly", state: "assembling", events: true, label: "Motion", prepare: func(t *testing.T, _ *BufferManager, set string) {
			if err := os.WriteFile(filepath.Join(set, "concat.txt"), []byte("file 'pre_000.mp4'\nfile 'event.mp4'\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "event entry deleted", state: "pinned", label: "event"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bm, job := interruptedFixture(t, "exit 1")
			if tc.state != "pinned" {
				if err := job.recoveryCheckpoint(tc.state, ""); err != nil {
					t.Fatal(err)
				}
			}
			if tc.prepare != nil {
				tc.prepare(t, bm, job.dir)
			}
			bm.releaseJob(job)
			n := &NVR{cameras: map[string]*Camera{"test": bm.camera}}
			if tc.events {
				n.events = []Event{job.event}
			}
			list := listEventLeftovers(n)
			for run, want := range []string{"published 1 interrupted", "kept 1 without a complete clip"} {
				var logged bytes.Buffer
				log.SetOutput(&logged)
				cleanEventLeftovers(context.Background(), n, list, 0, 0)
				log.SetOutput(os.Stderr)
				if !strings.Contains(logged.String(), want) {
					t.Errorf("run %d: log lacks %q:\n%s", run, want, logged.String())
				}
				assertInterruptedClip(t, bm, job.dir, tc.label, 20)
			}
			// A clip that the user deletes does not come back.
			if clips, _ := filepath.Glob(filepath.Join(bm.camera.RecordDir, "????????", "*.mp4")); len(clips) == 1 {
				os.Remove(clips[0])
			}
			cleanEventLeftovers(context.Background(), n, list, 0, 0)
			if clips, _ := filepath.Glob(filepath.Join(bm.camera.RecordDir, "????????", "*.mp4")); len(clips) != 0 {
				t.Errorf("a deleted clip came back: %v", clips)
			}
		})
	}
}

func TestCrashAfterPublicationMakesNoSecondClip(t *testing.T) {
	bm, job := interruptedFixture(t, "exit 1")
	bm.handleEvent(job)
	bm.releaseJob(job)
	path := filepath.Join(job.dir, ownedCheckpointName)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, bytes.Replace(data, []byte(`"state":"published"`), []byte(`"state":"publishing"`), 1), 0o600); err != nil {
		t.Fatal(err)
	}
	n := &NVR{cameras: map[string]*Camera{"test": bm.camera}}
	if done, err := recoverInterruptedEvent(context.Background(), n, listEventLeftovers(n)[0], filepath.Base(job.dir)); done || err != nil {
		t.Fatalf("published again: %v %v", done, err)
	}
	if clips, _ := filepath.Glob(filepath.Join(bm.camera.RecordDir, "????????", "*.mp4")); len(clips) != 1 {
		t.Fatalf("clips %v", clips)
	}
}
