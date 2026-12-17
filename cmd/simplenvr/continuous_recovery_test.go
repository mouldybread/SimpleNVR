package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func fakeToolsWithProbe(t *testing.T, ffmpegBody, probeBody string) {
	t.Helper()
	dir := t.TempDir()
	for name, body := range map[string]string{"ffmpeg": ffmpegBody, "ffprobe": probeBody} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+body), 0700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// The recorder relies on startup recovery to adopt a file left open by a crash. This pins that the name the
// segmenter is told to write has exactly the shape recovery accepts, and what recovery does with it.
func TestStartupRecoveryAdoptsSessionTemporary(t *testing.T) {
	installRecoveryContractTools(t, 0, 0, false)
	dir := t.TempDir()
	label := "Front_id_0123456789abcdef0123456789abcdef"
	start := time.Date(2026, 11, 10, 12, 0, 0, 0, time.UTC)
	stamp := start.Format("20060102_150405")
	name := stamp + "_" + label + ".mp4.tmp"
	if got := strings.NewReplacer("%Y%m%d_%H%M%S", stamp).Replace(continuousSegmentPattern(label)); got != name {
		t.Fatalf("pattern %q does not produce %q", continuousSegmentPattern(label), name)
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte("synthetic assembly evidence\n"), 0600); err != nil {
		t.Fatal(err)
	}
	modified := start.Add(90 * time.Second)
	if err := os.Chtimes(path, modified, modified); err != nil {
		t.Fatal(err)
	}
	if err := recoverStampedCameraTemps(context.Background(), dir, validateRecording); err != nil {
		t.Fatal(err)
	}
	files, err := filepath.Glob(filepath.Join(dir, "*", "*_partial.mp4"))
	if err != nil || len(files) != 1 {
		t.Fatal("want one recovered partial recording", files, err)
	}
	parsed, err := parseStampedName(filepath.Base(files[0]))
	if err != nil {
		t.Fatal(err)
	}
	if !parsed.Start.Equal(start) || !parsed.End.Equal(modified) {
		t.Fatal("recovered stamp must run from the file name to its last write", parsed)
	}
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatal("temporary file still present", err)
	}
}

func TestSessionKeepsUnpublishableSegmentAndReportsIt(t *testing.T) {
	fakeToolsWithProbe(t, fakeSegmentShell+`printf 'cannot be validated\n' > "$output"
printf '%s,0.000000,600.000000\n' "$output"
`, "exit 1\n")
	cam := &Camera{ID: "unpublishable", Name: "Front", RecordDir: t.TempDir(), RTSPUrl: "rtsp://fixture"}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	worker := beginContinuousHealth(ctx, cam)
	defer endContinuousHealth(cam, worker)
	err := recordContinuousSession(ctx, cam, 600)
	if got := noticeFrom(t, err); got.Code != "recording_publication_failed" {
		t.Fatalf("%+v", got)
	}
	noDiagnosticSecrets(t, err.Error())
	if got := snapshotContinuousHealth(cam); got.Code != "recording_publication_failed" || !got.Retrying {
		t.Fatalf("camera notice not set by the failed publication: %+v", got)
	}
	if published, _ := filepath.Glob(filepath.Join(cam.RecordDir, "*", "*.mp4")); len(published) != 0 {
		t.Fatal("published despite failed validation", published)
	}
	temporary, _ := filepath.Glob(filepath.Join(cam.RecordDir, "*.mp4.tmp"))
	if len(temporary) != 1 {
		t.Fatal("the unpublishable segment must stay for inspection", temporary)
	}
	if info, err := os.Stat(temporary[0]); err != nil || info.Size() == 0 {
		t.Fatal("retained segment lost its bytes", err)
	}
}

func TestRecorderRestartsSessionAfterFailureAndRecovers(t *testing.T) {
	count := filepath.Join(t.TempDir(), "count")
	t.Setenv("RESTART_COUNT_FILE", count)
	fakeContinuousTools(t, `n=$(cat "$RESTART_COUNT_FILE" 2>/dev/null || echo 0)
n=$((n+1))
echo $n > "$RESTART_COUNT_FILE"
test "$n" -ne 1 || exit 8
`+fakeSegmentShell+`printf 'second session\n' > "$output"
printf '%s,0.000000,600.000000\n' "$output"
`)
	cam := &Camera{ID: "restart", Name: "Front", RecordDir: t.TempDir(), RTSPUrl: "rtsp://fixture"}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var starts, ends []string
	attempt := func(c context.Context, cm *Camera, seconds int) error {
		starts = append(starts, snapshotContinuousHealth(cm).Code)
		err := recordContinuousSession(c, cm, seconds)
		ends = append(ends, snapshotContinuousHealth(cm).Code)
		return err
	}
	waits := 0
	runContinuousRecorder(ctx, cam, attempt, func(context.Context) bool {
		waits++
		return waits < 2
	})
	if waits != 2 || len(starts) != 2 {
		t.Fatalf("want two sessions with a wait after each, got %d waits and %d sessions", waits, len(starts))
	}
	if starts[0] != "" || starts[1] != "recorder_failed" {
		t.Fatalf("the failed first session must show as retrying while the second starts: %q", starts)
	}
	if ends[1] != "" {
		t.Fatalf("a published segment must clear the notice: %q", ends)
	}
	if raw, err := os.ReadFile(count); err != nil || strings.TrimSpace(string(raw)) != "2" {
		t.Fatalf("FFmpeg launches: %q %v", raw, err)
	}
	if files, _ := filepath.Glob(filepath.Join(cam.RecordDir, "*", "*.mp4")); len(files) != 1 {
		t.Fatal("want the second session's segment published", files)
	}
}

// Real FFmpeg, killed with no chance to write the file index. Nothing the recorder wrote may be lost: the open
// file is either published as a partial recording or stays on disk for inspection.
func TestKilledFFmpegKeepsOpenSegment(t *testing.T) {
	media := runtimeStorageMedia(t)
	pidsDir, real := installActiveRecorderFixture(t, media)
	cam := &Camera{ID: "killed", Name: "Killed", RecordDir: t.TempDir(), RTSPUrl: "rtsp://simplenvr-fixture"}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- recordContinuousSession(ctx, cam, 600) }()
	awaitActiveRecorder(t, "recorder never wrote", func() bool {
		return activeRecorderWriting(filepath.Join(cam.RecordDir, "*.mp4.tmp"))
	})
	pids := activeRecorderPIDs(t, pidsDir, real, 1)
	if err := syscall.Kill(pids[0], syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	var err error
	select {
	case err = <-done:
	case <-time.After(40 * time.Second):
		t.Fatal("session did not return after FFmpeg was killed")
	}
	if ctx.Err() != nil {
		t.Fatal("the kill was confused with cancellation")
	}
	noticeFrom(t, err)
	if _, statErr := os.Stat(fmt.Sprintf("/proc/%d", pids[0])); !os.IsNotExist(statErr) {
		t.Fatal("killed FFmpeg not reaped", statErr)
	}
	retained := func() bool {
		if published, _ := filepath.Glob(filepath.Join(cam.RecordDir, "*", "*_partial.mp4")); len(published) > 0 {
			return true
		}
		temporary, _ := filepath.Glob(filepath.Join(cam.RecordDir, "*.mp4.tmp"))
		for _, path := range temporary {
			if info, statErr := os.Stat(path); statErr == nil && info.Size() > 1024 {
				return true
			}
		}
		return false
	}
	if !retained() {
		t.Fatal("the open segment of a killed FFmpeg was lost")
	}
	_ = recoverStampedCameraTemps(context.Background(), cam.RecordDir, validateRecording)
	if !retained() {
		t.Fatal("startup recovery lost the open segment of a killed FFmpeg")
	}
}
