package main

import (
	"context"
	"os"
	"testing"
	"time"
)

func TestDiskLimitDeletesLeftoversWithTheirDay(t *testing.T) {
	const (
		temp = "20261030_000000_Cam.mp4.tmp" // the last write decides, not the name
		set  = "temp/event-1/event.mp4"
	)
	at := func(s string) time.Time {
		v, err := time.Parse("2006-01-02 15:04", s)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	for _, tc := range []struct {
		name    string
		days    []string
		used    float64
		written time.Time
		extra   string // another file in the event folder
		deleted bool
		keepSet bool
	}{
		{name: "same day", days: []string{"20261101", "20261102"}, used: 85, written: at("2026-11-01 23:59"), deleted: true},
		{name: "earlier day", days: []string{"20261101", "20261102"}, used: 85, written: at("2026-10-20 12:00"), deleted: true},
		{name: "next day", days: []string{"20261101", "20261102"}, used: 85, written: at("2026-11-02 00:00")},
		{name: "below the limit", days: []string{"20261101", "20261102"}, used: 50, written: at("2026-10-20 12:00")},
		{name: "only the newest day left", days: []string{"20261102"}, used: 85, written: at("2026-11-01 23:59"), deleted: true},
		{name: "written on the newest day", days: []string{"20261102"}, used: 85, written: at("2026-11-02 00:00")},
		{name: "no footage", used: 85, written: at("2026-11-02 00:00"), deleted: true},
		{name: "no footage but recent", used: 85, written: time.Now().Add(-23 * time.Hour)},
		{name: "recent although the day is over", days: []string{"29990101", "29990102"}, used: 85, written: time.Now().Add(-23 * time.Hour)},
		{name: "unknown file in the event folder", days: []string{"20261101", "20261102"}, used: 85, written: at("2026-11-01 12:00"), extra: "temp/event-1/note.txt", deleted: true, keepSet: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newPruneFixture(t, "a")
			f.n.cameras["a"].RetentionDays = 0
			for _, day := range tc.days {
				f.file("a", day+"/seg.mp4")
			}
			kept := []string{"loose.tmp", "temp/other/event.mp4", "buffer/b.mp4"}
			files := append([]string{temp, set}, kept...)
			if tc.extra != "" {
				files = append(files, tc.extra)
			}
			for _, rel := range files {
				f.file("a", rel)
				if err := os.Chtimes(f.path("a", rel), tc.written, tc.written); err != nil {
					t.Fatal(err)
				}
			}
			f.fs.setUsed(tc.used)
			f.p.runPass(context.Background())
			if f.exists("a", temp) == tc.deleted {
				t.Errorf("unfinished recording deleted=%v", !tc.deleted)
			}
			if want := tc.deleted && !tc.keepSet; f.exists("a", "temp/event-1") == want {
				t.Errorf("event folder deleted=%v", !want)
			}
			for _, rel := range kept {
				f.mustExist("a", rel)
			}
			if n := len(tc.days); n > 0 {
				f.mustExist("a", tc.days[n-1]+"/seg.mp4")
			}
			if len(recordingMediaOwnership.token) != 0 {
				t.Error("media lease kept")
			}
		})
	}
}

// Leftovers count as deleted space, so the pause rule and the message about an
// unreachable limit see a pass that deleted only leftovers.
func TestDiskLimitCountsLeftoversAsDeleted(t *testing.T) {
	f := newPruneFixture(t, "a")
	f.file("a", "20261102/seg.mp4")
	const temp = "20261030_000000_Cam.mp4.tmp"
	f.file("a", temp)
	old := time.Date(2026, 10, 30, 1, 0, 0, 0, time.UTC)
	if err := os.Chtimes(f.path("a", temp), old, old); err != nil {
		t.Fatal(err)
	}
	f.fs.setUsed(85)
	f.p.runPass(context.Background())
	f.mustBeGone("a", temp)
	if f.p.notMet || !f.p.guardActive || f.p.guardDeleted != 1 {
		t.Fatalf("notMet=%v guard=%v deleted=%d", f.p.notMet, f.p.guardActive, f.p.guardDeleted)
	}
}
