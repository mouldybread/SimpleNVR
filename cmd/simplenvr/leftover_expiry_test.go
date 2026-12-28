package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestRetentionDeletesOldUnfinishedRecordings(t *testing.T) {
	dir := t.TempDir()
	old := []string{"20000101_000000_Cam.mp4.tmp", "20000101_000000_20000101_000100_Cam.mp4.tmp", "20000101_000000_20000101_000100_motion_id_partial.mp4.tmp"}
	kept := []string{"20000102_000000_Cam.mp4.tmp", "notes.tmp", "other.mp4.tmp"}
	for _, name := range append(append([]string(nil), old...), kept...) {
		putCleanupFixture(t, filepath.Join(dir, name), "x")
	}
	// The name is old, but the file is still being written.
	now := time.Now()
	if err := os.Chtimes(filepath.Join(dir, kept[0]), now, now); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "outside")
	putCleanupFixture(t, outside, "x")
	link := "20000103_000000_Cam.mp4.tmp"
	if err := os.Symlink(outside, filepath.Join(dir, link)); err != nil {
		t.Fatal(err)
	}
	runProductionRetentionTick(dir)
	for _, name := range old {
		if _, err := os.Lstat(filepath.Join(dir, name)); !os.IsNotExist(err) {
			t.Errorf("%s is kept: %v", name, err)
		}
	}
	for _, name := range append(kept, link) {
		if _, err := os.Lstat(filepath.Join(dir, name)); err != nil {
			t.Errorf("%s was deleted: %v", name, err)
		}
	}
	if _, err := os.Stat(outside); err != nil {
		t.Error("the target of a symlink was deleted")
	}
}

func TestNoAgeLimitKeepsUnfinishedRecordings(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "20000101_000000_Cam.mp4.tmp")
	putCleanupFixture(t, path, "x")
	n := &NVR{cameras: map[string]*Camera{"a": {ID: "a", Name: "A", RecordDir: dir}}}
	ticks := make(chan time.Time, 1)
	ticks <- time.Now()
	close(ticks)
	runCleanupTicks(context.Background(), n, ticks)
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}
}

func TestEventsWithoutAgeLimitGoWithTheirFootage(t *testing.T) {
	day := time.Date(2026, 3, 10, 0, 0, 0, 0, time.UTC)
	events := func() []Event {
		return []Event{
			{ID: "before", CameraName: "A", StartTime: day.Add(-time.Second)},
			{ID: "first", CameraName: "A", StartTime: day},
			{ID: "later", CameraName: "A", StartTime: day.Add(48 * time.Hour)},
		}
	}
	run := func(cams map[string]*Camera, events []Event) (ids []string, saves int) {
		n := &NVR{cameras: cams, events: events}
		cleanupEventsForWithSave(context.Background(), n, func() error { saves++; return nil })
		for _, e := range n.events {
			ids = append(ids, e.ID)
		}
		return
	}
	withDays := func(days ...string) string {
		dir := t.TempDir()
		for _, d := range days {
			if err := os.Mkdir(filepath.Join(dir, d), 0o700); err != nil {
				t.Fatal(err)
			}
		}
		return dir
	}
	a := &Camera{ID: "a", Name: "A", RecordDir: withDays("20260310", "20260312")}
	for _, tc := range []struct {
		name  string
		cams  map[string]*Camera
		want  string
		saves int
	}{
		{"oldest day", map[string]*Camera{"a": a}, "[first later]", 1},
		{"shared name with older footage", map[string]*Camera{"a": a, "b": {ID: "b", Name: "A", RetentionDays: 5, RecordDir: withDays("20260301")}}, "[before first later]", 0},
		{"unreadable folder", map[string]*Camera{"a": a, "b": {ID: "b", Name: "A", RecordDir: filepath.Join(t.TempDir(), "missing")}}, "[before first later]", 0},
		{"no footage", map[string]*Camera{"a": {ID: "a", Name: "A", RecordDir: withDays()}}, "[before first later]", 0},
	} {
		if ids, saves := run(tc.cams, events()); fmt.Sprint(ids) != tc.want || saves != tc.saves {
			t.Errorf("%s: kept %v with %d saves, want %s with %d", tc.name, ids, saves, tc.want, tc.saves)
		}
	}
	many := make([]Event, maxEventsWithoutFootage+3)
	for i := range many {
		many[i] = Event{ID: fmt.Sprint(i), CameraName: "A", StartTime: day}
	}
	ids, saves := run(map[string]*Camera{"a": {ID: "a", Name: "A", RecordDir: withDays()}}, many)
	if len(ids) != maxEventsWithoutFootage || ids[0] != "3" || saves != 1 {
		t.Errorf("kept %d events from %s with %d saves", len(ids), ids[0], saves)
	}
}
