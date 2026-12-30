package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestFrontend runs every Node test in tests/frontend, so a new or renamed file needs no entry here.
// The zones cover UTC, a zone ahead of it and one with daylight saving time.
func TestFrontend(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		if os.Getenv("SIMPLENVR_REQUIRE_FFMPEG") == "1" {
			t.Fatal("CI requires Node.js for the frontend tests")
		}
		t.Skip("Node.js unavailable; frontend tests not run")
	}
	files, err := filepath.Glob("tests/frontend/*.cjs")
	if err != nil || len(files) == 0 {
		t.Fatal("no frontend tests found", err)
	}
	for _, file := range files {
		if strings.HasSuffix(file, "-fixture.cjs") {
			continue // shared by other tests
		}
		for _, zone := range []string{"UTC", "Asia/Hong_Kong", "America/Chicago"} {
			t.Run(strings.TrimSuffix(filepath.Base(file), ".cjs")+"/"+zone, func(t *testing.T) {
				t.Parallel()
				ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
				defer cancel()
				cmd := exec.CommandContext(ctx, node, file)
				cmd.Env = append(os.Environ(), "TZ="+zone)
				if output, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("%v\n%s", err, output)
				}
			})
		}
	}
}
