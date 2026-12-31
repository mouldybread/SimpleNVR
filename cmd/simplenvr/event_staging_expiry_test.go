package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestEventWorkingFilesExpireWithTheCameraRetention(t *testing.T) {
	const day = 24 * time.Hour
	full := map[string]time.Duration{"event.mp4": 3 * day, "concat.txt": 3 * day, "recovery.json": 3 * day, "assembly.part": 3 * day, "recovery.part": 3 * day, "recovery-retry.part": 3 * day, "recovery-concat.txt": 3 * day}
	for i := range maxRecoveryInputs {
		full[fmt.Sprintf("pre_%03d.mp4", i)] = 3 * day
	}
	for _, tc := range []struct {
		name    string
		days    int
		files   map[string]time.Duration // age by name
		folder  string
		deleted bool
	}{
		{name: "expired", days: 2, files: map[string]time.Duration{"pre_000.mp4": 3 * day, "event.mp4": 3 * day, "concat.txt": 3 * day, "recovery.json": 3 * day}, deleted: true},
		{name: "expired without a manifest", days: 2, files: map[string]time.Duration{"pre_000.mp4": 3 * day}, deleted: true},
		{name: "full interrupted recovery", days: 2, files: full, deleted: true},
		{name: "unrecognized retry", days: 2, files: map[string]time.Duration{"recovery.part": 3 * day, "recovery-other.part": 3 * day}},
		{name: "recent retry", days: 2, files: map[string]time.Duration{"assembly.part": 3 * day, "recovery-retry.part": day}},
		{name: "expired with an unfinished manifest", days: 2, files: map[string]time.Duration{"recovery-owned-00ff.json.tmp": 3 * day, "recovery-123.json.tmp": 3 * day}, deleted: true},
		{name: "one file is newer", days: 2, files: map[string]time.Duration{"pre_000.mp4": 3 * day, "event.mp4": day}},
		{name: "within retention", days: 4, files: map[string]time.Duration{"event.mp4": 3 * day}},
		{name: "no age limit", days: 0, files: map[string]time.Duration{"event.mp4": 900 * day}},
		{name: "unknown file", days: 2, files: map[string]time.Duration{"event.mp4": 3 * day, "note.txt": 3 * day}},
		{name: "new empty folder", days: 2},
		{name: "not an event folder", days: 2, folder: "saved", files: map[string]time.Duration{"event.mp4": 3 * day}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cam := &Camera{ID: "a", RecordDir: t.TempDir(), RetentionDays: tc.days}
			n := &NVR{cameras: map[string]*Camera{"a": cam}}
			if tc.folder == "" {
				tc.folder = "event-1"
			}
			dir := filepath.Join(cam.RecordDir, "temp", tc.folder)
			if err := os.MkdirAll(dir, 0700); err != nil {
				t.Fatal(err)
			}
			for name, age := range tc.files {
				path := filepath.Join(dir, name)
				if err := os.WriteFile(path, []byte("x"), 0600); err != nil {
					t.Fatal(err)
				}
				at := time.Now().Add(-age)
				if err := os.Chtimes(path, at, at); err != nil {
					t.Fatal(err)
				}
			}
			ticks := make(chan time.Time, 1)
			ticks <- time.Now()
			close(ticks)
			runCleanupTicks(context.Background(), n, ticks)
			left, err := os.ReadDir(dir)
			if tc.deleted != os.IsNotExist(err) || !tc.deleted && len(left) != len(tc.files) {
				t.Fatalf("deleted=%v, %d of %d files left, want deleted=%v", os.IsNotExist(err), len(left), len(tc.files), tc.deleted)
			}
			if len(recordingMediaOwnership.token) != 0 {
				t.Fatal("media lease kept")
			}
		})
	}
}

func TestEventWorkingFilesExpireInBoundedPassesAndNeverThroughLinks(t *testing.T) {
	camera, outside := t.TempDir(), t.TempDir()
	old := time.Now().Add(-48 * time.Hour)
	write := func(path string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("x"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, old, old); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(outside, "event.mp4"))
	temp := filepath.Join(camera, "temp")
	for i := range eventStagingExpiryLimit + 1 {
		write(filepath.Join(temp, "event-"+itoa(i), "event.mp4"))
	}
	if err := os.Symlink(outside, filepath.Join(temp, "event-link")); err != nil {
		t.Fatal(err)
	}
	linked := filepath.Join(temp, "event-linked-file")
	if err := os.Mkdir(linked, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "event.mp4"), filepath.Join(linked, "event.mp4")); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	lease, err := recordingMediaOwnership.acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer lease.release()
	allow := func() error { return nil }
	refuse := func() error { return errRecordingStateChanged }
	for _, step := range []struct {
		guard func() error
		left  int
		fails bool
	}{{refuse, eventStagingExpiryLimit + 3, true}, {allow, 3, false}, {allow, 2, false}} {
		if _, err := deleteEventStagingBefore(ctx, lease, camera, time.Now().Add(-24*time.Hour), step.guard); (err != nil) != step.fails {
			t.Fatal(err)
		}
		if left, _ := os.ReadDir(temp); len(left) != step.left {
			t.Fatalf("%d folders left, want %d", len(left), step.left)
		}
	}
	if _, err := os.Stat(filepath.Join(outside, "event.mp4")); err != nil {
		t.Fatal(err)
	}
	if err := expireCameraFootageLeased(ctx, lease, camera, 0, allow); err == nil {
		t.Fatal("no age limit accepted as a cutoff")
	}
}
