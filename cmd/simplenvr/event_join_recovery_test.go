package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func eventJoinFixture(t *testing.T, late bool) (*BufferManager, *bufferEvent, *NVR, string, string) {
	t.Helper()
	requireFFmpeg(t)
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Fatal(err)
	}
	bm := bufferFixture(t)
	bm.camera.RTSPUrl = "rtsp://camera.invalid/stream"
	bm.camera.bufferManager = bm
	bm.camera.IsRecording = true
	bm.camera.RecordingMode = ModeEventBased
	n := &NVR{cameras: map[string]*Camera{bm.camera.ID: bm.camera}}
	bin := t.TempDir()
	source, capture := filepath.Join(bin, "source.mp4"), filepath.Join(bin, "capture.mp4")
	bridgeFFmpeg(t, ffmpeg, "-f", "lavfi", "-i", "testsrc2=size=160x120:rate=10:duration=10", "-c:v", "libx264", "-preset", "ultrafast", "-g", "20", "-sc_threshold", "0", source)
	at := time.Now().UTC().Truncate(time.Second)
	exit := 0
	if late {
		at = at.Add(-2 * time.Minute)
		capture = source
	} else {
		ring := filepath.Join(bm.camera.RecordDir, "ring.mp4")
		bridgeFFmpeg(t, ffmpeg, "-i", source, "-c", "copy", "-t", "6", ring)
		bridgeFFmpeg(t, ffmpeg, "-ss", "2", "-i", source, "-c", "copy", "-t", "6", capture)
		bm.registerCompleted(ring, at.Add(-6*time.Second), at)
		exit = 1
	}
	shim := fmt.Sprintf("#!/bin/sh\ncase \"$*\" in\n*rtsp://*) cat '%s' > /proc/self/fd/3; exit %d ;;\n*) exec '%s' \"$@\" ;;\nesac\n", capture, exit, ffmpeg)
	if err := os.WriteFile(filepath.Join(bin, "ffmpeg"), []byte(shim), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	body := fmt.Sprintf(`{"camera_name":"Test","label":"Motion","start_time":"%s","duration_seconds":10}`, at.Format(time.RFC3339))
	w := httptest.NewRecorder()
	triggerEventHandlerWithState(w, httptest.NewRequest("POST", "/api/events/trigger", strings.NewReader(body)), n, func() error { return nil })
	if w.Code != 200 || len(bm.eventChan) != 1 || len(n.events) != 1 || !n.events[0].StartTime.Equal(at) {
		t.Fatal(w.Code, w.Body.String())
	}
	job := <-bm.eventChan
	t.Cleanup(func() {
		if len(bm.slots) > 0 {
			bm.releaseJob(job)
		}
	})
	return bm, job, n, source, ffmpeg
}

func checkJoinedClip(t *testing.T, bm *BufferManager, job *bufferEvent, source, ffmpeg string, seconds int, partial bool) {
	t.Helper()
	clips, err := filepath.Glob(filepath.Join(bm.camera.RecordDir, "????????", "*.mp4"))
	if err != nil || len(clips) != 1 {
		t.Fatalf("published clips %v: %v", clips, err)
	}
	clip := clips[0]
	stamp, err := parseStampedName(filepath.Base(clip))
	if err != nil {
		t.Fatal(err)
	}
	duration := recordingFileDuration(context.Background(), clip)
	if duration != time.Duration(seconds)*time.Second || !stamp.Start.Equal(job.preStart.Truncate(time.Second)) || !stamp.End.Equal(stampedCeilSecond(job.preStart.Add(duration))) || strings.HasSuffix(clip, "_partial.mp4") != partial {
		t.Errorf("clip=%s duration=%s want %ds from %s partial=%t", clip, duration, seconds, job.preStart, partial)
	}
	want, got := bridgePictures(t, ffmpeg, source), bridgePictures(t, ffmpeg, clip)
	if len(got) != seconds*10 {
		t.Fatalf("got %d frames, want %d", len(got), seconds*10)
	}
	for i, p := range got {
		if p.hash != want[i].hash || p.pts != want[i].pts {
			t.Fatalf("wrong frame %d", i)
		}
	}
}

func TestEventLateHTTPPublication(t *testing.T) {
	bm, job, n, source, ffmpeg := eventJoinFixture(t, true)
	marker := n.events[0].StartTime
	bm.handleEvent(job)
	if !n.events[0].StartTime.Equal(marker) || !job.recovery.RequestedStart.Equal(marker) || !job.recovery.RequestedEnd.Equal(marker.Add(10*time.Second)) || !job.preStart.Equal(n.events[0].CreatedAt) {
		t.Fatal("event request or marker changed")
	}
	bm.releaseJob(job)
	checkJoinedClip(t, bm, job, source, ffmpeg, 10, false)
}

func TestEventInterruptedMatchedJoin(t *testing.T) {
	for _, mode := range []string{"interrupted", "checkpoint", "legacy", "invalid", "segments"} {
		t.Run(mode, func(t *testing.T) {
			bm, job, n, source, ffmpeg := eventJoinFixture(t, false)
			ctx := context.Background()
			seconds := 8
			if mode == "interrupted" {
				bm.handleEvent(job)
			} else {
				if bm.recordEventDuration(job) != "" {
					t.Fatal("capture shim must exit unsuccessfully")
				}
				capture := filepath.Join(job.dir, "event.mp4")
				if err := bm.tryBridgeEventGap(ctx, job, capture); err != nil {
					t.Fatal(err)
				}
				if job.join == nil || !job.join.cut || job.join.frames != 20 {
					t.Fatal("fixture did not match mid-segment")
				}
				if mode == "segments" {
					job.join = &eventJoin{noCapture: true}
					seconds = 6
				}
				job.recovery.FailureCode = ""
				if err := job.recoveryCheckpoint("assembling", ""); err != nil {
					t.Fatal(err)
				}
				if mode == "legacy" || mode == "invalid" {
					if err := job.writeEventConcat(ctx, capture); err != nil {
						t.Fatal(err)
					}
				}
			}
			bm.releaseJob(job)
			if mode == "legacy" || mode == "invalid" {
				path := filepath.Join(job.dir, "recovery.json")
				data, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				var fields map[string]json.RawMessage
				if err := json.Unmarshal(data, &fields); err != nil {
					t.Fatal(err)
				}
				delete(fields, "join_plan")
				data, err = json.Marshal(fields)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, data, 0600); err != nil {
					t.Fatal(err)
				}
			}
			c := listEventLeftovers(n)[0]
			if mode == "checkpoint" {
				if err := os.WriteFile(filepath.Join(job.dir, "recovery.part"), []byte("interrupted retry"), 0600); err != nil {
					t.Fatal(err)
				}
				// A crash during concat must not expose an unmeasured candidate.
				if err := os.WriteFile(filepath.Join(job.dir, "assembly.part"), []byte("unfinished"), 0600); err != nil {
					t.Fatal(err)
				}
				if err := recoverStampedCameraTemps(ctx, c.dir, validateRecording); err != nil {
					t.Fatal(err)
				}
			}
			if mode == "invalid" {
				path := filepath.Join(job.dir, "concat.txt")
				if err := os.WriteFile(path, []byte("file 'pre_000.mp4'\noutpoint 200.000000\nduration 200.000000\nfile 'event.mp4'\n"), 0600); err != nil {
					t.Fatal(err)
				}
				before := recoveryContractTree(t, job.dir)
				if done, err := recoverInterruptedEvent(ctx, n, c, filepath.Base(job.dir)); done || err == nil {
					t.Fatal("invalid cut accepted")
				}
				if after := recoveryContractTree(t, job.dir); fmt.Sprint(before) != fmt.Sprint(after) {
					t.Fatal("invalid evidence modified")
				}
				return
			}
			for i := 0; i < 2; i++ {
				done, err := recoverInterruptedEvent(ctx, n, c, filepath.Base(job.dir))
				if err != nil || done != (i == 0 && mode != "interrupted") {
					t.Fatal(i, done, err)
				}
				checkJoinedClip(t, bm, job, source, ffmpeg, seconds, true)
				if mode == "checkpoint" {
					assertPublicationBytes(t, filepath.Join(job.dir, "recovery.part"), "interrupted retry")
				}
				m := recoveryContractReadback(t, bm, job.dir)
				if !m.Partial || m.State != "published" || !m.RequestedStart.Equal(n.events[0].StartTime) {
					t.Fatal(m)
				}
			}
		})
	}
}

func TestEventStartupTemporaryHandoff(t *testing.T) {
	bm, job, n, source, ffmpeg := eventJoinFixture(t, false)
	bm.handleEvent(job)
	bm.releaseJob(job)
	m := recoveryContractReadback(t, bm, job.dir)
	c := listEventLeftovers(n)[0]
	stamp, err := parseStampedName(m.OutputPublished)
	if err != nil {
		t.Fatal(err)
	}
	temp := filepath.Join(c.dir, m.OutputTemporary)
	if err := os.Rename(filepath.Join(c.dir, stampedDayName(stamp.Start), m.OutputPublished), temp); err != nil {
		t.Fatal(err)
	}
	m.State = "publishing"
	data, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeEventRecovery(job.dir, data); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for i := 0; i < 2; i++ {
		if done, err := recoverInterruptedEvent(ctx, n, c, filepath.Base(job.dir)); err != nil || done {
			t.Fatal(done, err)
		}
		if err := recoverStampedCameraTemps(ctx, c.dir, validateRecording); err != nil {
			t.Fatal(err)
		}
		checkJoinedClip(t, bm, job, source, ffmpeg, 8, true)
	}
}
