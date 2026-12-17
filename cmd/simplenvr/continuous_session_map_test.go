package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Without an explicit -map, real FFmpeg picks no streams for a segment output named *.mp4.tmp and fails with
// "Output file does not contain any stream" (exit 234). Fake tools cannot show that, so pin the arguments.
func TestContinuousSessionMapsStreamsExplicitly(t *testing.T) {
	argsFile := filepath.Join(t.TempDir(), "args.txt")
	t.Setenv("SESSION_ARGS_FILE", argsFile)
	fakeContinuousTools(t, `printf '%s\n' "$@" > "$SESSION_ARGS_FILE"
exit 8
`)
	cam := &Camera{ID: "map", Name: "Front", RecordDir: t.TempDir(), RTSPUrl: "rtsp://fixture/stream"}
	_ = recordContinuousSession(context.Background(), cam, 600)
	raw, err := os.ReadFile(argsFile)
	if err != nil {
		t.Fatal(err)
	}
	args := "\n" + string(raw)
	input := strings.Index(args, "\n-i\nrtsp://fixture/stream\n")
	mapped := strings.Index(args, "\n-map\n0:v:0\n-map\n0:a:0?\n-c\ncopy\n")
	if input < 0 || mapped < 0 || mapped < input {
		t.Fatalf("video and optional audio must be mapped explicitly after the input:%s", args)
	}
}
