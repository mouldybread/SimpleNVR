package main

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func bridgeFFmpeg(t *testing.T, binary string, args ...string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if out, err := exec.CommandContext(ctx, binary, append([]string{"-nostdin", "-hide_banner", "-loglevel", "error", "-y"}, args...)...).CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg %v: %v\n%s", args, err, out)
	}
}

// Decoded pictures, because joining rewrites the parameter sets in keyframes.
func bridgePictures(t *testing.T, ffmpeg, path string) []bridgePacket {
	t.Helper()
	out, err := exec.Command(ffmpeg, "-v", "error", "-i", path, "-map", "0:v:0", "-fps_mode", "passthrough", "-enc_time_base", "1:1000000", "-f", "framemd5", "-").Output()
	if err != nil {
		t.Fatal(err)
	}
	var pictures []bridgePacket
	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Split(line, ",")
		if strings.HasPrefix(line, "#") || len(fields) != 6 {
			continue
		}
		us, err := strconv.ParseInt(strings.TrimSpace(fields[2]), 10, 64)
		if err != nil {
			t.Fatal(err)
		}
		pictures = append(pictures, bridgePacket{hash: strings.TrimSpace(fields[5]), pts: float64(us) / 1e6})
	}
	return pictures
}

func bridgeAudioTimes(t *testing.T, path string) []float64 {
	t.Helper()
	out, err := exec.Command("ffprobe", "-v", "error", "-select_streams", "a:0", "-show_entries", "packet=pts_time", "-of", "csv=p=0", path).Output()
	if err != nil {
		t.Fatal(err)
	}
	var times []float64
	for _, field := range strings.Fields(string(out)) {
		v, err := strconv.ParseFloat(strings.Trim(field, ","), 64)
		if err != nil {
			t.Fatal(err)
		}
		times = append(times, v)
	}
	return times
}

// Real pinning, capture bookkeeping, bridging, assembly and publication. Only
// the camera connection is replaced. Every published frame is compared with the
// source, so a gap, a repeat or a wrong join time fails.
func TestEventClipJoinsPrebufferAndCaptureWithoutGapOrRepeat(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg unavailable")
	}
	const fps, seconds = 10, 4
	cases := []struct {
		name             string
		start            int // second at which the capture's video starts; segments are 0-6, 6-10 and 10-16
		bframes          int
		audio, audioLead bool
		none             bool // no segment had closed at the trigger
		noVideo          bool // the event ends before a keyframe; the segments cover it and 6 s more
		inputs           int
	}{
		{name: "middle of the open segment", start: 8, inputs: 2},
		{name: "with audio", start: 8, audio: true, inputs: 2},
		{name: "audio starts first", start: 8, audio: true, audioLead: true, inputs: 2},
		{name: "B-frames", start: 8, bframes: 2, inputs: 2},
		{name: "B-frames, audio starts first", start: 8, bframes: 2, audio: true, audioLead: true, inputs: 2},
		{name: "first frame of the open segment", start: 6, audio: true, audioLead: true, inputs: 1},
		{name: "first frame of the open segment, B-frames", start: 6, bframes: 2, audio: true, audioLead: true, inputs: 1},
		{name: "two segments later", start: 12, inputs: 3},
		{name: "replayed frames from a closed segment", start: 4, inputs: 1},
		{name: "no closed segment at the trigger", start: 4, none: true, inputs: 1},
		{name: "empty capture", start: 12, noVideo: true, inputs: 3},
		{name: "capture with sound only", start: 12, noVideo: true, audio: true, inputs: 3},
		{name: "empty capture, B-frames, no closed segment", start: 12, noVideo: true, none: true, bframes: 2, inputs: 3},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			source := filepath.Join(dir, "source.mp4")
			args := []string{"-f", "lavfi", "-i", "testsrc2=size=160x120:rate=10:duration=18"}
			if tc.audio {
				args = append(args, "-f", "lavfi", "-i", "anoisesrc=sample_rate=16000:duration=18:seed=1", "-c:a", "aac")
			}
			bridgeFFmpeg(t, ffmpeg, append(args, "-c:v", "libx264", "-preset", "veryfast", "-g", "20", "-keyint_min", "20", "-sc_threshold", "0", "-bf", strconv.Itoa(tc.bframes), "-pix_fmt", "yuv420p", source)...)
			bridgeFFmpeg(t, ffmpeg, "-i", source, "-c", "copy", "-f", "segment", "-segment_time", "5", "-segment_format", "mp4", "-reset_timestamps", "1", filepath.Join(dir, "segment_%d.mp4"))
			capture := filepath.Join(dir, "capture.mp4")
			// A tiny offset past the keyframe avoids seeking to the one before it.
			at := strconv.FormatFloat(float64(tc.start)+0.001, 'f', 3, 64)
			length := strconv.Itoa(seconds)
			if tc.noVideo && tc.audio {
				bridgeFFmpeg(t, ffmpeg, "-ss", at, "-i", source, "-vn", "-c", "copy", "-t", length, capture)
			} else if tc.noVideo {
				bridgeFFmpeg(t, ffmpeg, "-i", source, "-ss", "100", "-c", "copy", capture)
			} else if tc.audioLead {
				lead := strconv.FormatFloat(float64(tc.start)-0.7, 'f', 3, 64)
				bridgeFFmpeg(t, ffmpeg, "-itsoffset", "0.7", "-ss", at, "-i", source, "-ss", lead, "-i", source, "-map", "0:v", "-map", "1:a", "-c", "copy", "-t", length+".7", capture)
			} else {
				bridgeFFmpeg(t, ffmpeg, "-ss", at, "-i", source, "-c", "copy", "-t", length, capture)
			}

			bm := bufferFixture(t)
			bm.camera.RTSPUrl = "rtsp://camera.invalid/stream"
			bin := t.TempDir()
			shim := fmt.Sprintf("#!/bin/sh\ncase \"$*\" in\n*rtsp://*) cat '%s' > /proc/self/fd/3 ;;\n*) exec '%s' \"$@\" ;;\nesac\n", capture, ffmpeg)
			if err := os.WriteFile(filepath.Join(bin, "ffmpeg"), []byte(shim), 0700); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

			now := time.Now().UTC()
			clock := segmentClockSession{id: "bridge", startReturned: now.Add(-7 * time.Second)}
			bounds := []float64{0, 6, 10, 16}
			register := func(i int, received time.Time) {
				observation := clock.notice(received)
				observation.mediaBegin, observation.mediaEnd = bounds[i], bounds[i+1]
				begin := now.Add(time.Duration(bounds[i]-6) * time.Second)
				path := filepath.Join(bm.camera.RecordDir, fmt.Sprintf("ring_%d.mp4", i))
				if err := os.Rename(filepath.Join(dir, fmt.Sprintf("segment_%d.mp4", i)), path); err != nil {
					t.Fatal(err)
				}
				if !bm.registerCompletedObserved(path, begin, begin.Add(time.Duration(bounds[i+1]-bounds[i])*time.Second), observation) {
					t.Fatal("segment not registered")
				}
			}
			if !tc.none {
				register(0, now.Add(-6*time.Second))
			}
			event := bufferTestEvent("bridge")
			event.Duration = seconds
			if err := bm.TriggerEvent(event); err != nil {
				t.Fatal(err)
			}
			job := <-bm.eventChan
			released := false
			release := func() {
				if !released {
					released = true
					bm.releaseJob(job)
				}
			}
			defer release()
			if tc.none {
				register(0, time.Now())
			}
			closed := time.Now()
			if tc.start >= 10 {
				// The fake capture returns at once, so this segment has to have
				// closed before a capture of this length could have started.
				closed = now.Add(-5 * time.Second)
			}
			register(1, closed)
			ended := time.Now()
			if tc.noVideo {
				ended = now.Add((seconds + 2) * time.Second)
			}
			register(2, ended)
			bm.handleEvent(job)

			if len(job.preFiles) != tc.inputs || len(job.recovery.Inputs) != tc.inputs || job.recovery.PinnedCount != tc.inputs || job.recovery.State != "published" {
				t.Fatalf("inputs=%d manifest=%d pinned=%d state=%s, want %d published", len(job.preFiles), len(job.recovery.Inputs), job.recovery.PinnedCount, job.recovery.State, tc.inputs)
			}
			if s := job.timing.segmentClockSummary(); s.inputs != tc.inputs || s.observed != tc.inputs || s.sequenceBreaks+s.sessionChanges+s.declaredGaps+s.declaredOverlaps != 0 {
				t.Errorf("the selection no longer describes one unbroken segment sequence: %+v", s)
			}
			if data, err := json.Marshal(job.recovery); err != nil {
				t.Fatal(err)
			} else if _, err := parseRecoveryManifest(data, bm.camera.ID); err != nil {
				t.Errorf("recovery manifest refused: %v", err)
			}
			if !job.preStart.Equal(now.Add(-6 * time.Second)) {
				t.Errorf("clip starts at %v, want %v", job.preStart, now.Add(-6*time.Second))
			}
			clips, err := filepath.Glob(filepath.Join(bm.camera.RecordDir, "*", job.recovery.OutputPublished))
			if err != nil || len(clips) != 1 {
				t.Fatalf("published clips %v: %v", clips, err)
			}
			clip := clips[0]
			end := now.Add(seconds * time.Second)
			if tc.noVideo {
				end = now.Add(10 * time.Second)
			}
			if stamp, err := parseStampedName(filepath.Base(clip)); err != nil || stamp.End.Before(end) || stamp.End.Sub(end) > time.Second {
				t.Errorf("clip %s should end at %v: %v", clip, end, err)
			}
			want, got := bridgePictures(t, ffmpeg, source), bridgePictures(t, ffmpeg, clip)
			frames := (tc.start + seconds) * fps
			if len(got) < frames-3 || len(got) > frames+3 {
				t.Fatalf("clip has %d frames, want about %d", len(got), frames)
			}
			// Audio packets do not end on frame boundaries, so each file that is used
			// whole can move the rest by up to one packet (64 ms), sound included.
			const packet = 0.065
			// The last frames depend on how the fixture was cut with B-frames.
			for i, p := range got[:frames-3] {
				if p.hash != want[i].hash {
					t.Fatalf("frame %d is not the next source frame", i)
				}
				if drift := (p.pts - got[0].pts) - (want[i].pts - want[0].pts); math.Abs(drift) > packet {
					t.Fatalf("frame %d is %.4f s off", i, drift)
				}
			}
			if tc.audio {
				times := bridgeAudioTimes(t, clip)
				for i := 1; i < len(times); i++ {
					if step := times[i] - times[i-1]; step <= 0 || step > 0.2 {
						t.Fatalf("audio packet %d follows after %.4f s", i, step)
					}
				}
				if last := times[len(times)-1]; math.Abs(last-got[len(got)-1].pts) > 1 {
					t.Fatalf("audio ends at %.3f, video at %.3f", last, got[len(got)-1].pts)
				}
			}
			bm.bufferMutex.RLock()
			held := bm.bridgeHeld(bm.buffer[len(bm.buffer)-1].FilePath)
			bm.bufferMutex.RUnlock()
			if held {
				t.Error("segments stay held after assembly")
			}
			// The clip has everything, so the working files go. The ring dropping its
			// own names for the same footage must not prevent that.
			bm.pruneBefore(now.Add(time.Hour))
			old := filepath.Join(filepath.Dir(job.dir), "event-old")
			if out, err := exec.Command("cp", "-a", job.dir, old).CombinedOutput(); err != nil {
				t.Fatalf("%v: %s", err, out)
			}
			release()
			if _, err := os.Lstat(job.dir); !os.IsNotExist(err) {
				t.Errorf("working files remain after a complete clip: %v", err)
			}
			// A set that an earlier run left behind is recognised from its files alone.
			n := &NVR{cameras: map[string]*Camera{bm.camera.ID: bm.camera}}
			cleanEventLeftovers(context.Background(), n, listEventLeftovers(n), 0, 0)
			if _, err := os.Lstat(old); !os.IsNotExist(err) {
				t.Errorf("old working files remain after a complete clip: %v", err)
			}
			if after := bridgePictures(t, ffmpeg, clip); len(after) != len(got) {
				t.Errorf("clip changed from %d to %d frames", len(got), len(after))
			}
		})
	}
}

func bridgeFrames(names string) bridgeMedia {
	var m bridgeMedia
	for i, c := range names {
		m.packets = append(m.packets, bridgePacket{string(c), float64(i), float64(i)})
	}
	return m
}

func TestBridgeMatchIsExactAndUnique(t *testing.T) {
	for _, tc := range []struct {
		name, capture string
		files         []string
		file, packet  int
		found         bool
	}{
		{"inside a file", "CDEFGHIJ", []string{"AB", "xCDEFGHIJKL"}, 1, 1, true},
		{"across files", "CDEFGHIJ", []string{"ABCD", "EFGHIJKL"}, 0, 2, true},
		{"last frames of the newest file", "CDEFGHIJ", []string{"ABCDE"}, 0, 2, true},
		{"short capture", "CDE", []string{"ABCDEF"}, 0, 2, true},
		{"single frame", "C", []string{"ABCDEF"}, 0, 2, true},
		{"single frame twice", "C", []string{"ABCDCF"}, 0, 0, false},
		{"no video in the capture", "", []string{"ABCDEF"}, 0, 0, false},
		{"absent", "CDEFGHIJ", []string{"ABCDEFGxIJ"}, 0, 0, false},
		{"still picture", "SSSSSSSS", []string{"SSSSSSSSSSSS"}, 0, 0, false},
		{"no files", "CDEFGHIJ", nil, 0, 0, false},
	} {
		files := make([]bridgeMedia, 0)
		for _, f := range tc.files {
			files = append(files, bridgeFrames(f))
		}
		file, packet, found := matchBridge(files, bridgeFrames(tc.capture))
		if found != tc.found || found && (file != tc.file || packet != tc.packet) {
			t.Errorf("%s: got %d/%d %v", tc.name, file, packet, found)
		}
	}
}

func TestBridgeSegmentsSurvivePruningOnlyWhileNeeded(t *testing.T) {
	bm, job := selectionTimingJob(t)
	selected := job.timing.selectedAt
	clock := segmentClockSession{id: "hold", startReturned: selected.Add(-time.Minute)}
	add := func(name string, received time.Time) string {
		path := filepath.Join(bm.camera.RecordDir, name)
		if err := os.WriteFile(path, []byte(strings.Repeat("p", 2048)), 0600); err != nil {
			t.Fatal(err)
		}
		if !bm.registerCompletedObserved(path, received.Add(-5*time.Second), received, clock.notice(received)) {
			t.Fatal("segment not registered")
		}
		return path
	}
	needed := add("needed.mp4", selected.Add(3*time.Second))
	late := add("late.mp4", selected.Add(bridgeHoldAfter+time.Second))
	exists := func(path string) bool { _, err := os.Stat(path); return err == nil }
	bm.pruneBefore(selected.Add(time.Hour))
	if !exists(needed) || exists(late) {
		t.Fatalf("while recording: needed=%v late=%v", exists(needed), exists(late))
	}
	bm.releaseJob(job)
	bm.pruneBefore(selected.Add(time.Hour))
	if exists(needed) || len(bm.buffer) != 0 || len(bm.bridgeHolds) != 0 {
		t.Fatal("a finished event keeps segments in the prebuffer")
	}
}

// A short capture ends before the open segment closes. The wait ends when that
// segment arrives, and does not start when no segmenter could deliver it.
func TestBridgeWaitsForTheOpenSegmentOnly(t *testing.T) {
	bm, job := selectionTimingJob(t)
	s := job.timing
	s.runEntered, s.runReturned, s.runStage = s.pinnedAt, time.Now(), eventCaptureRunSucceeded
	s.duration = 1
	begin := time.Now()
	if got := bm.waitForBridge(context.Background(), s, 0.5); len(got) != 0 || time.Since(begin) > time.Second {
		t.Fatalf("waited %v without a segmenter", time.Since(begin))
	}
	bm.segmenting.Store(true)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	begin = time.Now()
	if bm.waitForBridge(ctx, s, 0.5); time.Since(begin) > time.Second {
		t.Fatal("a stopped recorder kept waiting")
	}
	for len(bm.slots) < cap(bm.slots) {
		bm.slots <- struct{}{}
	}
	begin = time.Now()
	if bm.waitForBridge(context.Background(), s, 0.5); time.Since(begin) > time.Second {
		t.Fatal("a waiting clip kept the last place from the next event")
	}
	for len(bm.slots) > 1 {
		<-bm.slots
	}
	// The capture lasted 1 s and its first video frame came after 0.5 s, so a
	// segment that closes before that frame does not end the wait.
	clock := segmentClockSession{id: "wait", startReturned: s.runReturned.Add(-time.Minute)}
	add := func(name string, after time.Duration) {
		path := filepath.Join(bm.camera.RecordDir, name)
		if err := os.WriteFile(path, []byte(strings.Repeat("p", 2048)), 0600); err != nil {
			t.Error(err)
		}
		closed := s.runReturned.Add(after)
		bm.registerCompletedObserved(path, closed.Add(-time.Second), closed, clock.notice(closed))
	}
	add("early.mp4", 100*time.Millisecond)
	time.AfterFunc(300*time.Millisecond, func() { add("open.mp4", 600*time.Millisecond) })
	if got := bm.waitForBridge(context.Background(), s, 0.5); len(got) != 2 || filepath.Base(got[1].segment.FilePath) != "open.mp4" {
		t.Fatalf("got %d segments", len(got))
	}
}

// Without a segment that closed after the event, a clip must not count as
// complete. The footage is in no other clip unless a newer event is waiting too.
func TestEventWithoutVideoWaitsForItsOwnFootage(t *testing.T) {
	bm, job := selectionTimingJob(t)
	s := job.timing
	s.duration = 1
	add := func(name string, closed time.Time) {
		path := filepath.Join(bm.camera.RecordDir, name)
		if err := os.WriteFile(path, []byte(strings.Repeat("p", 2048)), 0600); err != nil {
			t.Error(err)
		}
		clock := segmentClockSession{id: name, startReturned: closed.Add(-time.Minute)}
		bm.registerCompletedObserved(path, closed.Add(-time.Second), closed, clock.notice(closed))
	}
	add("during.mp4", s.selectedAt.Add(500*time.Millisecond))
	if got, covered := bm.waitForEventSegments(context.Background(), s); covered || len(got) != 1 {
		t.Fatalf("a segment from the middle of the event covers it: %d %v", len(got), covered)
	}
	bm.segmenting.Store(true)
	for len(bm.slots) < cap(bm.slots) {
		bm.slots <- struct{}{}
	}
	newer := &bufferEvent{}
	bm.holdBridge(newer, s.selectedAt.Add(time.Second))
	begin := time.Now()
	if _, covered := bm.waitForEventSegments(context.Background(), s); covered || time.Since(begin) > time.Second {
		t.Fatal("kept the last place although a newer event has the footage")
	}
	bm.releaseBridge(newer)
	time.AfterFunc(300*time.Millisecond, func() { add("after.mp4", s.selectedAt.Add(3*time.Second)) })
	if got, covered := bm.waitForEventSegments(context.Background(), s); !covered || len(got) != 2 {
		t.Fatalf("gave up its only footage: %d %v", len(got), covered)
	}
	for len(bm.slots) > 1 {
		<-bm.slots
	}
}
