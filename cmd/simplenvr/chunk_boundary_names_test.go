package main

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Issue #54. The old per-chunk recorder stamped the start before FFmpeg launched and the end when FFmpeg
// exited. stampedFinalPath truncates the start and rounds the end up to whole seconds. These tests pin what
// the export plan does with two names stamped that way, for different delays between one chunk ending and
// the next one starting. Names overlap by up to a second (rounding, joined silently) or leave a gap of a
// second or more (joined and noted). The current recorder stamps from when a segment closes, so its names
// overlap by 0 or 1 s; see continuous_anchor_test.go.

func boundaryClip(t *testing.T, dir string, start, end time.Time, label string) recordingInterval {
	t.Helper()
	path, err := stampedFinalPath(dir, start, end, label, false)
	if err != nil {
		t.Fatal(err)
	}
	stamp, err := parseStampedName(filepath.Base(path))
	if err != nil {
		t.Fatal(err)
	}
	return recordingInterval{CameraID: "front", Path: path, Start: stamp.Start, End: stamp.End, Size: 1}
}

func TestChunkBoundaryStampsAgainstExportPlan(t *testing.T) {
	dir := t.TempDir()
	firstStart := time.Date(2026, 11, 10, 0, 0, 0, 300*int(time.Millisecond), time.UTC)
	firstEnd := firstStart.Add(10*time.Second + 400*time.Millisecond) // 00:00:10.7, stamped end 00:00:11
	cases := []struct {
		name  string
		delay time.Duration
		notes string
	}{
		{"no delay, names overlap by a second", 0, ""},
		{"250 ms", 250 * time.Millisecond, ""},
		{"300 ms, next start reaches the stamped end", 300 * time.Millisecond, ""},
		{"1.2 s", 1200 * time.Millisecond, ""},
		{"1.3 s, next start is a whole second late", 1300 * time.Millisecond, "gap"},
		{"4 s", 4 * time.Second, "gap"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			secondStart := firstEnd.Add(tc.delay)
			secondEnd := secondStart.Add(10*time.Second + 400*time.Millisecond)
			first := boundaryClip(t, dir, firstStart, firstEnd, "a")
			second := boundaryClip(t, dir, secondStart, secondEnd, "b")
			window := timelineWindow{Start: first.Start, End: second.End}
			plan, err := buildExportPlan([]recordingInterval{first, second}, window)
			kinds := make([]string, 0, len(plan.Notes))
			for _, note := range plan.Notes {
				kinds = append(kinds, note.Kind)
			}
			if err != nil || len(plan.Parts) != 2 || plan.NeedsTrim || strings.Join(kinds, ",") != tc.notes {
				t.Fatalf("expected a two-part plan with notes %q, got %+v, %v (first %s-%s, second %s-%s)",
					tc.notes, plan, err, first.Start, first.End, second.Start, second.End)
			}
		})
	}
}

// Names never show a gap smaller than one second: truncating the start and rounding the end up
// can only move the boundary towards overlap, so a measured media gap under a second is
// invisible in the names.
func TestChunkBoundaryNamesNeverShowSubSecondGap(t *testing.T) {
	dir := t.TempDir()
	base := time.Date(2026, 11, 10, 0, 0, 0, 0, time.UTC)
	for offsetMs := 0; offsetMs < 1000; offsetMs += 50 {
		firstEnd := base.Add(10*time.Second + time.Duration(offsetMs)*time.Millisecond)
		for delayMs := 0; delayMs < 1000; delayMs += 50 {
			secondStart := firstEnd.Add(time.Duration(delayMs) * time.Millisecond)
			first := boundaryClip(t, dir, base, firstEnd, "a")
			second := boundaryClip(t, dir, secondStart, secondStart.Add(10*time.Second), "b")
			if second.Start.After(first.End) {
				t.Fatalf("name gap with end offset %d ms and delay %d ms: first ends %s, second starts %s",
					offsetMs, delayMs, first.End, second.Start)
			}
		}
	}
}
