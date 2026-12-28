package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestEventStagingIsDeletedOnlyForACompletePublishedClip(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg unavailable")
	}
	media := t.TempDir()
	pre, capture, silent := filepath.Join(media, "pre.mp4"), filepath.Join(media, "capture.mp4"), filepath.Join(media, "silent.mp4")
	for path, seed := range map[string]string{pre: "1", capture: "2"} {
		bridgeFFmpeg(t, ffmpeg, "-f", "lavfi", "-i", "testsrc2=size=160x120:rate=10:duration=2", "-f", "lavfi", "-i", "anoisesrc=sample_rate=16000:duration=2:seed="+seed, "-vf", "hue=h="+seed+"0", "-c:v", "libx264", "-preset", "ultrafast", "-pix_fmt", "yuv420p", "-c:a", "aac", path)
	}
	bridgeFFmpeg(t, ffmpeg, "-i", capture, "-vn", "-c", "copy", silent)
	const (
		normal     = `exec "$REAL" "$@"`
		withoutPre = `for last do :; done; exec "$REAL" -nostdin -v error -y -i event.mp4 -c copy -f mp4 "$last"`
		noAudio    = `for last do :; done; exec "$REAL" -nostdin -v error -y -f concat -i concat.txt -an -c copy -f mp4 "$last"`
		repeated   = `for last do :; done; printf "file '%s/event.mp4'\nfile '%s/event.mp4'\n" "$PWD" "$PWD" > "$TMPDIR/twice.txt"; exec "$REAL" -nostdin -v error -y -f concat -safe 0 -i "$TMPDIR/twice.txt" -c copy -f mp4 "$last"`
		failing    = `"$REAL" "$@"; exit 1`
	)
	for _, tc := range []struct {
		name, assemble, capture string
		before                  func(t *testing.T, bm *BufferManager, job *bufferEvent, clip string)
		deleted                 bool
	}{
		{name: "complete", assemble: normal, capture: capture, deleted: true},
		{name: "stopped after publication", assemble: normal, capture: capture, deleted: true, before: func(_ *testing.T, bm *BufferManager, _ *bufferEvent, _ string) { bm.cancel() }},
		{name: "input left out without an error", assemble: withoutPre, capture: capture},
		{name: "same number of frames but the wrong ones", assemble: repeated, capture: capture},
		{name: "sound left out without an error", assemble: noAudio, capture: capture},
		{name: "assembly failed", assemble: failing, capture: capture},
		{name: "capture without video", assemble: normal, capture: silent},
		{name: "clip deleted before the cleanup", assemble: normal, capture: capture, before: func(t *testing.T, _ *BufferManager, _ *bufferEvent, clip string) {
			if err := os.Remove(clip); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "unknown file in the folder", assemble: normal, capture: capture, before: func(t *testing.T, _ *BufferManager, job *bufferEvent, _ string) {
			if err := os.WriteFile(filepath.Join(job.dir, "note.txt"), []byte("not ours"), 0600); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bm := bufferFixture(t)
			bm.camera.RTSPUrl = "rtsp://camera.invalid/stream"
			bin := t.TempDir()
			shim := fmt.Sprintf("#!/bin/sh\nREAL='%s'\ncase \"$*\" in\n*rtsp://*) cat '%s' > /proc/self/fd/3 ;;\n*) %s ;;\nesac\n", ffmpeg, tc.capture, tc.assemble)
			if err := os.WriteFile(filepath.Join(bin, "ffmpeg"), []byte(shim), 0700); err != nil {
				t.Fatal(err)
			}
			t.Setenv("TMPDIR", bin)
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
			event := bufferTestEvent("cleanup")
			event.Duration = 2
			if err := bm.TriggerEvent(event); err != nil {
				t.Fatal(err)
			}
			job := <-bm.eventChan
			bm.handleEvent(job)
			clips, err := filepath.Glob(filepath.Join(bm.camera.RecordDir, "*", "*.mp4"))
			if err != nil || len(clips) != 1 {
				bm.releaseJob(job)
				t.Fatalf("published clips %v: %v", clips, err)
			}
			if tc.before != nil {
				tc.before(t, bm, job, clips[0])
			}
			bm.releaseJob(job)
			if len(bm.slots) != 0 || job.inventory != nil || job.recoveryBorrow != nil || len(recordingMediaOwnership.token) != 0 {
				t.Fatal("cleanup kept the event's place, files or lease")
			}
			_, err = os.Lstat(job.dir)
			if tc.deleted {
				if !os.IsNotExist(err) {
					t.Fatalf("working files remain: %v", err)
				}
				if n, err := countMediaFrames(t.Context(), clips[0]); err != nil || n.video != 40 || n.audio == 0 {
					t.Fatalf("clip damaged by the cleanup: %+v %v", n, err)
				}
				return
			}
			for _, name := range []string{"pre_000.mp4", "event.mp4", "concat.txt", "recovery.json"} {
				if _, err := os.Lstat(filepath.Join(job.dir, name)); err != nil {
					t.Errorf("%s is gone although the clip is not complete", name)
				}
			}
		})
	}
}

func TestVideoFramesMayOnlyGrowInKeyframes(t *testing.T) {
	input := []videoFrame{{900, true}, {40, false}, {55, false}}
	for _, tc := range []struct {
		name string
		clip []videoFrame
		same bool
	}{
		{"equal", []videoFrame{{900, true}, {40, false}, {55, false}}, true},
		{"parameter sets added", []videoFrame{{930, true}, {40, false}, {55, false}}, true},
		{"keyframe shrank", []videoFrame{{899, true}, {40, false}, {55, false}}, false},
		{"order", []videoFrame{{900, true}, {55, false}, {40, false}}, false},
		{"other frame", []videoFrame{{900, true}, {40, false}, {56, false}}, false},
		{"keyframe moved", []videoFrame{{900, true}, {40, true}, {55, false}}, false},
	} {
		if got := sameVideoFrames(tc.clip, input); got != tc.same {
			t.Errorf("%s: got %v", tc.name, got)
		}
	}
}

func TestMediaFrameCountsRefuseUnclearFiles(t *testing.T) {
	stream := func(kind, frames string) string {
		return fmt.Sprintf(`{"codec_type":%q,"nb_frames":%q}`, kind, frames)
	}
	for _, tc := range []struct {
		streams []string
		want    mediaFrameCount
		ok      bool
	}{
		{[]string{stream("video", "40"), stream("audio", "32")}, mediaFrameCount{40, 32}, true},
		{[]string{stream("audio", "32"), stream("video", "40"), stream("data", "")}, mediaFrameCount{40, 32}, true},
		{[]string{stream("audio", "32")}, mediaFrameCount{0, 32}, true},
		{[]string{`{"codec_type":"video"}`}, mediaFrameCount{}, false},
		{[]string{stream("video", "N/A")}, mediaFrameCount{}, false},
		{[]string{stream("video", "-1")}, mediaFrameCount{}, false},
		{[]string{stream("video", "1"), stream("video", "2")}, mediaFrameCount{}, false},
	} {
		got, err := decodeMediaFrameCount([]byte(`{"streams":[` + strings.Join(tc.streams, ",") + `]}`))
		if (err == nil) != tc.ok || tc.ok && got != tc.want {
			t.Errorf("%v: got %+v, %v", tc.streams, got, err)
		}
	}
}

// assertEventStagingOutcome is for tests that finish a real published event.
func assertEventStagingOutcome(t *testing.T, job *bufferEvent, deleted bool, final string) {
	t.Helper()
	if _, err := os.Stat(final); err != nil {
		t.Fatal("published clip removed", err)
	}
	_, err := os.Lstat(job.dir)
	if job.keepStaging == deleted || os.IsNotExist(err) != deleted || err != nil && !deleted {
		t.Fatalf("working files deleted=%v keep=%v (%v), want deleted=%v", os.IsNotExist(err), job.keepStaging, err, deleted)
	}
}
