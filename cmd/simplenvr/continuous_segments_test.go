package main

import (
	"context"
	"errors"
	"io"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"testing/iotest"
	"time"
)

func continuousSegmentTestName(start time.Time, label string) string {
	return start.UTC().Truncate(time.Second).Format("20060102_150405") + "_" + label + ".mp4.tmp"
}

func TestContinuousSegmentPattern(t *testing.T) {
	if got := continuousSegmentPattern("Front_ab12"); got != "%Y%m%d_%H%M%S_Front_ab12.mp4.tmp" {
		t.Fatal(got)
	}
}

func TestNewContinuousSegment(t *testing.T) {
	dir := t.TempDir()
	label := "Front_ab12"
	name := "20261110_120000_Front_ab12.mp4.tmp"
	segment, err := newContinuousSegment(dir, continuousSegmentRow{Path: "/elsewhere/" + name, Begin: 5, End: 605.4}, label)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 11, 10, 12, 0, 0, 0, time.UTC)
	if segment.Path != filepath.Join(dir, name) || !segment.Start.Equal(start) || !segment.End.Equal(start.Add(600400*time.Millisecond)) || segment.Label != label {
		t.Fatalf("unexpected segment %+v", segment)
	}
	bad := []struct {
		name  string
		row   continuousSegmentRow
		label string
	}{
		{"other label", continuousSegmentRow{Path: "20261110_120000_Other_ab12.mp4.tmp", End: 600}, label},
		{"published name", continuousSegmentRow{Path: "20261110_120000_Front_ab12.mp4", End: 600}, label},
		{"impossible time", continuousSegmentRow{Path: "20261340_120000_Front_ab12.mp4.tmp", End: 600}, label},
		{"short name", continuousSegmentRow{Path: "x.mp4.tmp", End: 600}, label},
		{"zero length", continuousSegmentRow{Path: name, Begin: 5, End: 5}, label},
		{"negative length", continuousSegmentRow{Path: name, Begin: 10, End: 5}, label},
		{"not a number", continuousSegmentRow{Path: name, End: math.NaN()}, label},
		{"infinite", continuousSegmentRow{Path: name, End: math.Inf(1)}, label},
		{"over a day", continuousSegmentRow{Path: name, End: 24*3600 + 1}, label},
		{"label with a space", continuousSegmentRow{Path: "20261110_120000_Front ab12.mp4.tmp", End: 600}, "Front ab12"},
		{"empty label", continuousSegmentRow{Path: "20261110_120000_.mp4.tmp", End: 600}, ""},
	}
	for _, tc := range bad {
		if _, err := newContinuousSegment(dir, tc.row, tc.label); !errors.Is(err, errContinuousSegmentRow) {
			t.Errorf("%s: want errContinuousSegmentRow, got %v", tc.name, err)
		}
	}
}

// Two consecutive files cover contiguous media, so the second file's name second is the floor of the instant
// where the first one ends. Whatever fraction of a second the first file started at, the stamped names must
// overlap by 0 or 1 s and never leave a gap.
func TestContinuousSegmentNamesNeverGapAtBoundaries(t *testing.T) {
	dir := t.TempDir()
	label := "Front_ab12"
	base := time.Date(2026, 11, 10, 12, 0, 0, 0, time.UTC)
	stamp := func(row continuousSegmentRow) (time.Time, time.Time) {
		segment, err := newContinuousSegment(dir, row, label)
		if err != nil {
			t.Fatal(err)
		}
		final, err := stampedFinalPath(dir, segment.Start, segment.End, label, false)
		if err != nil {
			t.Fatal(err)
		}
		parsed, err := parseStampedName(filepath.Base(final))
		if err != nil {
			t.Fatal(err)
		}
		return parsed.Start, parsed.End
	}
	for fractionMs := 0; fractionMs < 1000; fractionMs += 50 {
		for _, firstMs := range []int{599500, 600000, 600400, 602000, 603999} {
			firstStart := base.Add(time.Duration(fractionMs) * time.Millisecond)
			first := time.Duration(firstMs) * time.Millisecond
			secondStart := firstStart.Add(first)
			second := 600 * time.Second
			_, firstEnd := stamp(continuousSegmentRow{Path: continuousSegmentTestName(firstStart, label), Begin: 0, End: first.Seconds()})
			nextStart, _ := stamp(continuousSegmentRow{Path: continuousSegmentTestName(secondStart, label), Begin: first.Seconds(), End: (first + second).Seconds()})
			overlap := firstEnd.Sub(nextStart)
			if overlap < 0 || overlap > time.Second {
				t.Fatalf("fraction %d ms, first %d ms: first ends %s, second starts %s", fractionMs, firstMs, firstEnd, nextStart)
			}
		}
	}
}

func TestReadContinuousSegmentList(t *testing.T) {
	dir := t.TempDir()
	label := "Front_ab12"
	list := "20261110_120000_Front_ab12.mp4.tmp,0.000000,600.000000\n" +
		"short,1\n" +
		"20261110_121000_Front_ab12.mp4.tmp,600.0,abc\n" +
		"20261110_121000_Front_ab12.mp4.tmp,600.000000,1200.000000\n"
	var got []string
	skipped, err := readContinuousSegmentList(strings.NewReader(list), dir, label, func(segment continuousSegment) {
		got = append(got, filepath.Base(segment.Path))
	})
	if err != nil || skipped != 2 {
		t.Fatalf("skipped %d, err %v", skipped, err)
	}
	want := []string{"20261110_120000_Front_ab12.mp4.tmp", "20261110_121000_Front_ab12.mp4.tmp"}
	if !reflect.DeepEqual(got, want) {
		t.Fatal(got)
	}
}

func TestReadContinuousSegmentListStopsOnPipeError(t *testing.T) {
	pipeErr := errors.New("pipe closed")
	r := io.MultiReader(strings.NewReader("20261110_120000_Front_ab12.mp4.tmp,0,600\n"), iotest.ErrReader(pipeErr))
	calls := 0
	_, err := readContinuousSegmentList(r, t.TempDir(), "Front_ab12", func(continuousSegment) { calls++ })
	if !errors.Is(err, pipeErr) || calls != 1 {
		t.Fatalf("err %v, calls %d", err, calls)
	}
}

func TestContinuousSegmentPublisherKeepsOrderAndContinuesAfterFailure(t *testing.T) {
	var mu sync.Mutex
	var order []string
	var reported []bool
	publish := func(segment continuousSegment) error {
		mu.Lock()
		defer mu.Unlock()
		order = append(order, segment.Label)
		if segment.Label == "fail" {
			return errors.New("injected")
		}
		return nil
	}
	report := func(segment continuousSegment, err error) {
		mu.Lock()
		defer mu.Unlock()
		reported = append(reported, err != nil)
	}
	p := newContinuousSegmentPublisher(4, publish, report)
	for _, label := range []string{"a", "fail", "c"} {
		if !p.submit(continuousSegment{Path: "/x/" + label, Label: label}) {
			t.Fatal("queue refused a segment")
		}
	}
	p.close()
	if !reflect.DeepEqual(order, []string{"a", "fail", "c"}) || !reflect.DeepEqual(reported, []bool{false, true, false}) {
		t.Fatal(order, reported)
	}
	if p.submit(continuousSegment{Label: "late"}) {
		t.Fatal("closed publisher accepted a segment")
	}
	p.close()
}

func TestContinuousSegmentPublisherRefusesWhenFull(t *testing.T) {
	started := make(chan struct{}, 2)
	release := make(chan struct{})
	p := newContinuousSegmentPublisher(1, func(continuousSegment) error {
		started <- struct{}{}
		<-release
		return nil
	}, nil)
	if !p.submit(continuousSegment{Label: "one"}) {
		t.Fatal("first segment refused")
	}
	<-started
	if !p.submit(continuousSegment{Label: "two"}) {
		t.Fatal("second segment refused with room in the queue")
	}
	if p.submit(continuousSegment{Label: "three"}) {
		t.Fatal("full queue accepted a segment")
	}
	close(release)
	p.close()
}

func TestPublishContinuousSegment(t *testing.T) {
	installRecoveryContractTools(t, 0, 0, false)
	dir := t.TempDir()
	label := "Front_ab12"
	name := "20261110_120000_Front_ab12.mp4.tmp"
	if err := os.WriteFile(filepath.Join(dir, name), []byte("synthetic assembly evidence\n"), 0600); err != nil {
		t.Fatal(err)
	}
	segment, err := newContinuousSegment(dir, continuousSegmentRow{Path: name, Begin: 0, End: 600.4}, label)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := publishContinuousSegment(ctx, dir, segment); err != nil {
		t.Fatal("publication must continue after cancellation:", err)
	}
	files, err := filepath.Glob(filepath.Join(dir, "*", "*.mp4"))
	if err != nil || len(files) != 1 {
		t.Fatal(files, err)
	}
	stamp, err := parseStampedName(filepath.Base(files[0]))
	if err != nil {
		t.Fatal(err)
	}
	if !stamp.Start.Equal(time.Date(2026, 11, 10, 12, 0, 0, 0, time.UTC)) || !stamp.End.Equal(time.Date(2026, 11, 10, 12, 10, 1, 0, time.UTC)) {
		t.Fatal("wrong stamp", stamp)
	}
	assertPublicationBytes(t, files[0], "synthetic assembly evidence\n")
	if _, err := os.Lstat(segment.Path); !os.IsNotExist(err) {
		t.Fatal("temporary file still present", err)
	}
}

func TestPublishContinuousSegmentFailureLeavesNoPublishedFile(t *testing.T) {
	installRecoveryContractTools(t, 0, 0, true)
	dir := t.TempDir()
	name := "20261110_120000_Front_ab12.mp4.tmp"
	if err := os.WriteFile(filepath.Join(dir, name), []byte("synthetic assembly evidence\n"), 0600); err != nil {
		t.Fatal(err)
	}
	segment, err := newContinuousSegment(dir, continuousSegmentRow{Path: name, End: 600}, "Front_ab12")
	if err != nil {
		t.Fatal(err)
	}
	if err := publishContinuousSegment(context.Background(), dir, segment); err == nil {
		t.Fatal("validation failure was not reported")
	}
	files, err := filepath.Glob(filepath.Join(dir, "*", "*.mp4"))
	if err != nil || len(files) != 0 {
		t.Fatal("published despite failed validation", files, err)
	}
}
