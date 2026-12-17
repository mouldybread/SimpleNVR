package main

import (
	"errors"
	"path/filepath"
	"testing"
	"time"
)

// Issue #54. recordSegment stamps the start before FFmpeg launches and the end when FFmpeg
// exits. stampedFinalPath truncates the start and rounds the end up to whole seconds. These
// tests pin what the export plan does with two names stamped that way, for different delays
// between one chunk ending and the next process being launched.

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
		want  error
	}{
		{"no delay", 0, errExportPlanOverlap},
		{"250 ms", 250 * time.Millisecond, errExportPlanOverlap},
		{"300 ms, next start reaches the stamped end", 300 * time.Millisecond, nil},
		{"1.2 s", 1200 * time.Millisecond, nil},
		{"1.3 s, next start is a whole second late", 1300 * time.Millisecond, errExportPlanGap},
		{"4 s", 4 * time.Second, errExportPlanGap},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			secondStart := firstEnd.Add(tc.delay)
			secondEnd := secondStart.Add(10*time.Second + 400*time.Millisecond)
			first := boundaryClip(t, dir, firstStart, firstEnd, "a")
			second := boundaryClip(t, dir, secondStart, secondEnd, "b")
			window := timelineWindow{Start: first.Start, End: second.End}
			plan, err := buildExportPlan([]recordingInterval{first, second}, window)
			if tc.want == nil {
				if err != nil || len(plan.Parts) != 2 || plan.NeedsTrim {
					t.Fatalf("expected a clean two-part plan, got %+v, %v (first %s-%s, second %s-%s)",
						plan, err, first.Start, first.End, second.Start, second.End)
				}
				return
			}
			if !errors.Is(err, tc.want) {
				t.Fatalf("want %v, got %v (first %s-%s, second %s-%s)",
					tc.want, err, first.Start, first.End, second.Start, second.End)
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
