package main

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func resStatTestRow(at time.Time) resStatSample {
	sample := resStatSample{Time: at}
	sample.set("io_wchar", 123456789012)
	sample.set("psi_io_some_avg60", 0.25)
	sample.set("pub_count", 0)
	sample.set("fs_used_pct", 71.5)
	return sample
}

func resStatTestLines(t *testing.T, path string) []string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimRight(string(data), "\n"), "\n")
}

func TestResStatColumns(t *testing.T) {
	seen := map[string]bool{}
	for _, name := range resStatColumns {
		if name == "" || name == resStatTimeColumn || name == resStatCamerasColumn || seen[name] {
			t.Errorf("column %q is empty, reserved or repeated", name)
		}
		seen[name] = true
	}
	if len(resStatKnownColumn) != len(resStatColumns) {
		t.Errorf("known column set has %d names for %d columns", len(resStatKnownColumn), len(resStatColumns))
	}
	if header := resStatHeader(); header[0] != "time" || header[len(header)-1] != "restarts_by_camera" || len(header) != len(resStatColumns)+2 {
		t.Errorf("header wrong: %v", header)
	}
}

func TestResStatRawRoundTrip(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "stats")
	sample := resStatTestRow(time.Date(2026, 12, 18, 1, 2, 3, 0, time.UTC))
	sample.Cameras = `cam1:2;"odd,name":1`
	if err := appendResStatSample(dir, sample); err != nil {
		t.Fatal(err)
	}
	got, skipped, err := readResStatRaw(resStatRawPath(dir, sample.Time))
	if err != nil || skipped != 0 || len(got) != 1 {
		t.Fatalf("read: %d samples, %d skipped, %v", len(got), skipped, err)
	}
	if !got[0].Time.Equal(sample.Time) || got[0].Cameras != sample.Cameras {
		t.Fatalf("time or cameras changed: %+v", got[0])
	}
	if !reflect.DeepEqual(got[0].Values, sample.Values) {
		t.Fatalf("values changed: got %v, want %v", got[0].Values, sample.Values)
	}
	// A measured 0 stays 0, and a value that was not read stays absent.
	if value, ok := got[0].Values["pub_count"]; !ok || value != 0 {
		t.Errorf("pub_count: %v, %v", value, ok)
	}
	if _, ok := got[0].Values["io_rchar"]; ok {
		t.Error("io_rchar was not read but came back present")
	}
}

func TestResStatSetIgnoresUnknownColumns(t *testing.T) {
	var sample resStatSample
	sample.set("no_such_column", 5)
	if len(sample.Values) != 0 {
		t.Fatalf("unknown column stored: %v", sample.Values)
	}
}

func TestResStatRawHeaderOnceAndUTCDay(t *testing.T) {
	dir := t.TempDir()
	chicago := time.FixedZone("CST", -6*3600)
	// 20:30 on 17 December in Chicago is 02:30 on 18 December in UTC.
	late := resStatTestRow(time.Date(2026, 12, 17, 20, 30, 0, 0, chicago))
	later := resStatTestRow(time.Date(2026, 12, 17, 20, 31, 0, 0, chicago))
	next := resStatTestRow(time.Date(2026, 12, 18, 0, 0, 0, 0, time.UTC).Add(24 * time.Hour))
	for _, sample := range []resStatSample{late, later, next} {
		if err := appendResStatSample(dir, sample); err != nil {
			t.Fatal(err)
		}
	}
	if base := filepath.Base(resStatRawPath(dir, late.Time)); base != "20261218.csv" {
		t.Fatalf("day file is %s, want the UTC day 20261218.csv", base)
	}
	lines := resStatTestLines(t, resStatRawPath(dir, late.Time))
	if len(lines) != 3 || !strings.HasPrefix(lines[0], "time,interval_s,io_wchar") {
		t.Fatalf("want a header and two rows, got %d lines: %v", len(lines), lines[0])
	}
	if lines = resStatTestLines(t, filepath.Join(dir, "raw", "20261219.csv")); len(lines) != 2 {
		t.Fatalf("the next UTC day should have its own file with a header and one row, got %d lines", len(lines))
	}
	if err := appendResStatSample(dir, resStatSample{}); err == nil {
		t.Fatal("a sample without a time must be refused")
	}
}

func TestResStatAppendAfterCutShortRow(t *testing.T) {
	dir := t.TempDir()
	first := time.Date(2026, 12, 18, 1, 0, 0, 0, time.UTC)
	for i := 0; i < 2; i++ {
		if err := appendResStatSample(dir, resStatTestRow(first.Add(time.Duration(i)*time.Minute))); err != nil {
			t.Fatal(err)
		}
	}
	path := resStatRawPath(dir, first)
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString("2026-12-18T01:02:00Z,60,12"); err != nil {
		t.Fatal(err)
	}
	f.Close()
	if err := appendResStatSample(dir, resStatTestRow(first.Add(3*time.Minute))); err != nil {
		t.Fatal(err)
	}
	got, skipped, err := readResStatRaw(path)
	if err != nil || len(got) != 3 || skipped != 1 {
		t.Fatalf("want 3 good rows and 1 skipped, got %d, %d, %v", len(got), skipped, err)
	}
	if !got[2].Time.Equal(first.Add(3 * time.Minute)) {
		t.Fatalf("the new row joined the damaged one: %v", got[2].Time)
	}
}

func TestResStatReadTolerantOfOtherVersions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "20261218.csv")
	text := "time,io_wchar,unknown_col,pub_count,restarts_by_camera\n" +
		"2026-12-18T00:00:00Z,5,zzz,7,camX:1\n" +
		"2026-12-18T00:01:00Z,6\n" +
		"notatime,1,2,3,\n" +
		"2026-12-18T00:02:00Z,abc,1,2,\n"
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	got, skipped, err := readResStatRaw(path)
	if err != nil || len(got) != 1 || skipped != 3 {
		t.Fatalf("want 1 good row and 3 skipped, got %d, %d, %v", len(got), skipped, err)
	}
	want := map[string]float64{"io_wchar": 5, "pub_count": 7}
	if !reflect.DeepEqual(got[0].Values, want) || got[0].Cameras != "camX:1" {
		t.Fatalf("got %+v", got[0])
	}
}

func TestResStatReadEmptyAndBadFiles(t *testing.T) {
	dir := t.TempDir()
	empty := filepath.Join(dir, "empty.csv")
	if err := os.WriteFile(empty, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if got, skipped, err := readResStatRaw(empty); err != nil || len(got) != 0 || skipped != 0 {
		t.Fatalf("empty file: %d, %d, %v", len(got), skipped, err)
	}
	bad := filepath.Join(dir, "bad.csv")
	if err := os.WriteFile(bad, []byte("when,io_wchar\n1,2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := readResStatRaw(bad); err == nil {
		t.Fatal("a file without a time column must be an error")
	}
	if _, _, err := readResStatRaw(filepath.Join(dir, "missing.csv")); err == nil {
		t.Fatal("a missing file must be an error")
	}
}

func TestResStatPruneRaw(t *testing.T) {
	dir := t.TempDir()
	rawDir := filepath.Join(dir, "raw")
	if err := os.MkdirAll(rawDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for day := 1; day <= 18; day++ {
		if err := os.WriteFile(filepath.Join(rawDir, fmt.Sprintf("202612%02d.csv", day)), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"notes.txt", "20261399.csv", "foo.csv"} {
		if err := os.WriteFile(filepath.Join(rawDir, name), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// A folder named like an old raw file is not a raw file.
	if err := os.Mkdir(filepath.Join(rawDir, "20261101.csv"), 0o755); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 18, 0, 10, 0, 0, time.UTC)

	removed, err := pruneResStatRaw(dir, 7, now)
	if err != nil || removed != 11 {
		t.Fatalf("removed %d, %v; want 11 (the 1st to the 11th)", removed, err)
	}
	for day := 1; day <= 18; day++ {
		_, statErr := os.Stat(filepath.Join(rawDir, fmt.Sprintf("202612%02d.csv", day)))
		if kept := statErr == nil; kept != (day >= 12) {
			t.Errorf("day %d: kept=%v, want %v", day, kept, day >= 12)
		}
	}
	for _, name := range []string{"notes.txt", "20261399.csv", "foo.csv", "20261101.csv"} {
		if _, err := os.Stat(filepath.Join(rawDir, name)); err != nil {
			t.Errorf("%s should have been left alone: %v", name, err)
		}
	}

	// One day keeps only today.
	if removed, err := pruneResStatRaw(dir, 1, now); err != nil || removed != 6 {
		t.Fatalf("keep 1 day: removed %d, %v; want 6 (the 12th to the 17th)", removed, err)
	}
	if _, err := os.Stat(filepath.Join(rawDir, "20261218.csv")); err != nil {
		t.Fatalf("today's file was removed: %v", err)
	}
	if _, err := pruneResStatRaw(dir, 0, now); err == nil {
		t.Fatal("a retention of 0 days must be refused, not delete everything")
	}
}

func TestResStatPruneRawMissingFolder(t *testing.T) {
	if removed, err := pruneResStatRaw(filepath.Join(t.TempDir(), "stats"), 7, time.Now()); err != nil || removed != 0 {
		t.Fatalf("missing raw folder: %d, %v", removed, err)
	}
}

func TestResStatState(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "stats")
	if state, err := readResStatState(dir); err != nil || state != (resStatState{}) {
		t.Fatalf("missing state file: %+v, %v", state, err)
	}
	want := resStatState{LastDay: "20261217", AppStart: time.Date(2026, 12, 18, 0, 5, 0, 0, time.UTC), LastSample: time.Date(2026, 12, 18, 1, 2, 0, 0, time.UTC)}
	if err := writeResStatState(dir, want); err != nil {
		t.Fatal(err)
	}
	got, err := readResStatState(dir)
	if err != nil || got.LastDay != want.LastDay || !got.AppStart.Equal(want.AppStart) || !got.LastSample.Equal(want.LastSample) {
		t.Fatalf("round trip: %+v, %v", got, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "state.json.tmp")); !os.IsNotExist(err) {
		t.Fatalf("temporary state file left behind: %v", err)
	}

	if err := os.WriteFile(filepath.Join(dir, "state.json"), []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	if state, err := readResStatState(dir); err == nil || state != (resStatState{}) {
		t.Fatalf("corrupt state file: %+v, %v; want the zero state and an error", state, err)
	}
}

func TestResStatAtomicWriteFailureLeavesNothing(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "no", "such", "folder")
	if err := writeResStatFileAtomic(filepath.Join(missing, "x.json"), []byte("{}")); err == nil {
		t.Fatal("expected an error when the folder does not exist")
	}
	if _, err := os.Stat(missing); !os.IsNotExist(err) {
		t.Fatalf("the failed write created %s", missing)
	}
}
