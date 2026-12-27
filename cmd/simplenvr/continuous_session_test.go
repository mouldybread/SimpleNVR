package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A fake ffmpeg that ends with $pattern (the last argument) and $output (the pattern with the time filled in).
const fakeSegmentShell = `for pattern do :; done
stamp=$(date -u +%Y%m%d_%H%M%S)
output=$(printf '%s' "$pattern" | sed "s/%Y%m%d_%H%M%S/$stamp/")
`

func TestContinuousSessionPublishesEverySegmentAndClearsHealth(t *testing.T) {
	fakeContinuousTools(t, fakeSegmentShell+`printf 'one\n' > "$output"
printf '%s,0.000000,600.400000\n' "$output"
sleep 1
stamp=$(date -u +%Y%m%d_%H%M%S)
second=$(printf '%s' "$pattern" | sed "s/%Y%m%d_%H%M%S/$stamp/")
printf 'two\n' > "$second"
printf '%s,600.400000,1200.800000\n' "$second"
`)
	cam := &Camera{ID: "rotate", Name: "Front", RecordDir: t.TempDir(), RTSPUrl: "rtsp://fixture"}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	worker := beginContinuousHealth(ctx, cam)
	defer endContinuousHealth(cam, worker)
	updateContinuousHealth(cam, worker, &continuousRecordingError{notice: continuousRecordingNotice{Code: "upstream_rtsp_unavailable", Message: "safe"}})
	if snapshotContinuousHealth(cam).Code == "" {
		t.Fatal("fixture failure not recorded")
	}
	err := recordContinuousSession(ctx, cam, 600)
	if got := noticeFrom(t, err); got.Code != "recording_stream_ended" {
		t.Fatalf("%+v", got)
	}
	if snapshotContinuousHealth(cam).Code != "" {
		t.Fatal("published segment did not clear the camera notice")
	}
	files, globErr := filepath.Glob(filepath.Join(cam.RecordDir, "*", "*.mp4"))
	if globErr != nil || len(files) != 2 {
		t.Fatal("want two published segments", files, globErr)
	}
	for _, file := range files {
		if strings.HasSuffix(file, "_partial.mp4") {
			t.Fatal("normal rotation published as partial", file)
		}
	}
	if loose, _ := filepath.Glob(filepath.Join(cam.RecordDir, "*.tmp")); len(loose) != 0 {
		t.Fatal("temporary output left behind", loose)
	}
}

func TestContinuousSessionPublishesInterruptedSegmentAsPartial(t *testing.T) {
	fakeContinuousTools(t, fakeSegmentShell+`trap 'kill $pid 2>/dev/null; printf "%s,0.000000,12.500000\n" "$output"; exit 255' INT
sleep 30 & pid=$!
printf 'interrupted\n' > "$output"
wait $pid
`)
	cam := &Camera{ID: "interrupt", Name: "Front", RecordDir: t.TempDir(), RTSPUrl: "rtsp://fixture"}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- recordContinuousSession(ctx, cam, 600) }()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if tmp, _ := filepath.Glob(filepath.Join(cam.RecordDir, "*.mp4.tmp")); len(tmp) == 1 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatal("intentional cancellation became a failure", err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("session did not stop after cancellation")
	}
	files, err := filepath.Glob(filepath.Join(cam.RecordDir, "*", "*_partial.mp4"))
	if err != nil || len(files) != 1 {
		t.Fatal("want one partial recording", files, err)
	}
	if tmp, _ := filepath.Glob(filepath.Join(cam.RecordDir, "*.tmp")); len(tmp) != 0 {
		t.Fatal("temporary output left behind", tmp)
	}
}

func TestContinuousSessionWatchdogRestartsStalledProcess(t *testing.T) {
	old := continuousStallGrace
	continuousStallGrace = 0
	defer func() { continuousStallGrace = old }()
	fakeContinuousTools(t, `sleep 30 & pid=$!
trap 'kill $pid 2>/dev/null; exit 255' INT
wait $pid
`)
	cam := &Camera{ID: "stall", Name: "Front", RecordDir: t.TempDir(), RTSPUrl: "rtsp://fixture"}
	start := time.Now()
	err := recordContinuousSession(context.Background(), cam, 1)
	if got := noticeFrom(t, err); got.Code != "recording_timeout" {
		t.Fatalf("%+v", got)
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("stall cause lost")
	}
	if time.Since(start) > 15*time.Second {
		t.Fatal("stalled process was not stopped promptly")
	}
}

func TestContinuousSessionCommandLine(t *testing.T) {
	argsFile := filepath.Join(t.TempDir(), "args.txt")
	t.Setenv("SESSION_ARGS_FILE", argsFile)
	fakeContinuousTools(t, `printf '%s\n' "$@" > "$SESSION_ARGS_FILE"
exit 8
`)
	cam := &Camera{ID: "args", Name: "Front", RecordDir: t.TempDir(), RTSPUrl: "rtsp://fixture/stream"}
	_ = recordContinuousSession(context.Background(), cam, 600)
	raw, err := os.ReadFile(argsFile)
	if err != nil {
		t.Fatal(err)
	}
	args := strings.Split(strings.TrimSpace(string(raw)), "\n")
	after := func(flag string) string {
		for i, arg := range args {
			if arg == flag && i+1 < len(args) {
				return args[i+1]
			}
		}
		return ""
	}
	for flag, want := range map[string]string{"-rtsp_transport": "tcp", "-timeout": rtspIdleTimeout, "-i": "rtsp://fixture/stream", "-c": "copy", "-f": "segment", "-segment_time": "600", "-segment_format": "mp4", "-reset_timestamps": "1", "-strftime": "1", "-segment_list": "pipe:1", "-segment_list_type": "csv"} {
		if got := after(flag); got != want {
			t.Errorf("%s = %q, want %q", flag, got, want)
		}
	}
	last := args[len(args)-1]
	if !strings.HasPrefix(last, "%Y%m%d_%H%M%S_Front_") || !strings.HasSuffix(last, ".mp4.tmp") {
		t.Fatal("unexpected output pattern", last)
	}
}

// The first file of a session is short and its row arrives after several seconds without data.
func TestContinuousSessionStampsSilentCameraAtItsMedia(t *testing.T) {
	fakeContinuousTools(t, fakeSegmentShell+`printf 'one\n' > "$output"
sleep 6
printf '%s,0.000000,1.000000\n' "$output"
`)
	cam := &Camera{ID: "silent", Name: "Front", RecordDir: t.TempDir(), RTSPUrl: "rtsp://fixture"}
	start := time.Now()
	_ = recordContinuousSession(context.Background(), cam, 600)
	files, err := filepath.Glob(filepath.Join(cam.RecordDir, "*", "*.mp4"))
	if err != nil || len(files) != 1 {
		t.Fatal("want one recording", files, err)
	}
	stamp, err := parseStampedName(filepath.Base(files[0]))
	if err != nil {
		t.Fatal(err)
	}
	if late := stamp.Start.Sub(start); late > 3*time.Second {
		t.Fatalf("recording stamped %s after its media", late)
	}
}
