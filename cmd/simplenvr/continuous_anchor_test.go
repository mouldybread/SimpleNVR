package main

import (
	"path/filepath"
	"testing"
	"time"
)

func anchoredNames(t *testing.T, dir, label string, segments ...continuousSegment) (starts, ends []time.Time) {
	t.Helper()
	for _, segment := range segments {
		final, err := stampedFinalPath(dir, segment.Start, segment.End, label, false)
		if err != nil {
			t.Fatal(err)
		}
		parsed, err := parseStampedName(filepath.Base(final))
		if err != nil {
			t.Fatal(err)
		}
		starts, ends = append(starts, parsed.Start), append(ends, parsed.End)
	}
	return starts, ends
}

// A first file starts as long before its row arrived as it lasted, whatever its file name says. The muxer opens
// the first file only after FFmpeg has probed the input, so the name second can be seconds too late.
func TestAnchoredFirstSegmentStartsWhereItsMediaStarted(t *testing.T) {
	arrival := time.Date(2026, 11, 10, 12, 10, 3, 500*int(time.Millisecond), time.UTC)
	provisional := continuousSegment{Start: time.Date(2026, 11, 10, 12, 0, 2, 0, time.UTC), End: time.Date(2026, 11, 10, 12, 0, 12, 0, time.UTC)}
	got := provisional.anchoredAt(arrival, time.Time{})
	if !got.End.Equal(arrival) || !got.Start.Equal(arrival.Add(-10*time.Second)) {
		t.Fatalf("first segment must run from arrival minus its length to arrival: %+v", got)
	}
}

// Whatever the arrival fraction and the jitter between one file's length and the wall time between rows, two
// consecutive files of a session meet at one instant, so their stamped names overlap by 0 or 1 s, never more.
func TestAnchoredSegmentsOverlapByZeroOrOneSecond(t *testing.T) {
	dir, label := t.TempDir(), "Front_ab12"
	base := time.Date(2026, 11, 10, 12, 0, 0, 0, time.UTC)
	for fractionMs := 0; fractionMs < 1000; fractionMs += 25 {
		for _, jitterMs := range []int{-900, -300, -50, -1, 0, 1, 50, 300, 900} {
			for _, lengthMs := range []int{9999, 10000, 10400, 12000} {
				length := time.Duration(lengthMs) * time.Millisecond
				firstArrival := base.Add(time.Duration(fractionMs) * time.Millisecond)
				secondArrival := firstArrival.Add(length).Add(time.Duration(jitterMs) * time.Millisecond)
				first := continuousSegment{Start: base, End: base.Add(length), Label: label}.anchoredAt(firstArrival, time.Time{})
				second := continuousSegment{Start: base, End: base.Add(length), Label: label}.anchoredAt(secondArrival, first.End)
				starts, ends := anchoredNames(t, dir, label, first, second)
				overlap := ends[0].Sub(starts[1])
				if overlap < 0 || overlap > time.Second {
					t.Fatalf("fraction %d ms, jitter %d ms, length %d ms: first ends %s, second starts %s", fractionMs, jitterMs, lengthMs, ends[0], starts[1])
				}
			}
		}
	}
}

// After a stall longer than a second the next file keeps its own arrival time and does not pretend to be
// contiguous with the previous one.
func TestAnchoredSegmentAfterALongStallStartsAtItsOwnTime(t *testing.T) {
	base := time.Date(2026, 11, 10, 12, 0, 0, 0, time.UTC)
	first := continuousSegment{Start: base, End: base.Add(10 * time.Second)}.anchoredAt(base.Add(10*time.Second), time.Time{})
	lateArrival := base.Add(25 * time.Second)
	second := continuousSegment{Start: base, End: base.Add(10 * time.Second)}.anchoredAt(lateArrival, first.End)
	if !second.Start.Equal(lateArrival.Add(-10 * time.Second)) {
		t.Fatalf("a 5 s discontinuity must stay visible: %+v", second)
	}
}

// A camera that goes silent leaves the file open until the connection ends. The row then arrives long after the last
// frame, and the file must not be stamped later by the silence.
func TestSilentCameraDoesNotMoveSegment(t *testing.T) {
	base := time.Date(2026, 11, 10, 12, 0, 0, 0, time.UTC)
	segment := continuousSegment{Start: base, End: base.Add(200 * time.Second), Label: "Front_ab12"}
	got := segment.anchoredAt(base.Add(260*time.Second), base).notAfterOpen(base)
	if !got.Start.Equal(base) || !got.End.Equal(base.Add(200*time.Second)) {
		t.Fatalf("silence moved the segment: %+v", got)
	}
	// A normally closed file, with or without jitter, keeps what anchoredAt gave it.
	for _, jitter := range []time.Duration{-900 * time.Millisecond, 0, 900 * time.Millisecond, 1900 * time.Millisecond} {
		anchored := segment.anchoredAt(base.Add(200*time.Second+jitter), base)
		if got := anchored.notAfterOpen(base); got != anchored {
			t.Fatalf("jitter %s changed a normal segment: %+v", jitter, got)
		}
	}
	if anchored := segment.anchoredAt(base.Add(260*time.Second), time.Time{}); anchored.notAfterOpen(time.Time{}) != anchored {
		t.Fatal("an unknown open time must change nothing")
	}
}

func TestFirstSegmentOpened(t *testing.T) {
	start := time.Date(2026, 11, 10, 12, 0, 0, 400*int(time.Millisecond), time.UTC)
	name := time.Date(2026, 11, 10, 12, 0, 3, 0, time.UTC)
	got := firstSegmentOpened(start, start.Add(60*time.Second), name)
	if off := got.Sub(name).Abs(); off >= time.Second {
		t.Fatalf("open time %s is not the name second %s", got, name)
	}
	// The clock was set between the session start and the file: no usable open time.
	for _, bad := range []time.Time{name.Add(-time.Hour), name.Add(time.Hour)} {
		if got := firstSegmentOpened(start, start.Add(60*time.Second), bad); !got.IsZero() {
			t.Fatalf("name %s accepted as %s", bad, got)
		}
	}
}
