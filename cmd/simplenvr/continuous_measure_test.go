package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Issue 54 measurement, not a regression test: it runs the real recordContinuousSession against a live RTSP
// camera and reports what was recorded. It is skipped unless SIMPLENVR_MEASURE_RTSP_URL is set. The
// issue-54-recorder-measure workflow sets it up.
//
// Gaps cannot be read from the files: every file restarts its timestamps at zero. The measure is wall clock
// against media. A file appears when the segment muxer closes it, so the time between two consecutive files
// appearing should equal the length of the later file. Anything the recorder failed to write, or any stall that
// lost data, shows up as the sum of those differences growing.

func measureEnvInt(name string, fallback int) int {
	if value, err := strconv.Atoi(os.Getenv(name)); err == nil && value > 0 {
		return value
	}
	return fallback
}

func measureFileDuration(path string) (float64, error) {
	out, err := exec.Command("ffprobe", "-v", "error", "-show_entries", "format=duration", "-of", "csv=p=0", path).Output()
	if err != nil {
		return 0, err
	}
	return strconv.ParseFloat(strings.TrimSpace(string(out)), 64)
}

func measureStats(values []float64) string {
	if len(values) == 0 {
		return "n/a"
	}
	sorted := append([]float64(nil), values...)
	sort.Float64s(sorted)
	return fmt.Sprintf("%.3f / %.3f / %.3f", sorted[0], sorted[len(sorted)/2], sorted[len(sorted)-1])
}

func TestMeasureContinuousRecorder(t *testing.T) {
	url := os.Getenv("SIMPLENVR_MEASURE_RTSP_URL")
	if url == "" {
		t.Skip("set SIMPLENVR_MEASURE_RTSP_URL to run the recorder measurement")
	}
	seconds := measureEnvInt("SIMPLENVR_MEASURE_SEGMENT_SECONDS", 10)
	want := measureEnvInt("SIMPLENVR_MEASURE_SEGMENTS", 6)
	title := os.Getenv("SIMPLENVR_MEASURE_TITLE")
	cam := &Camera{ID: "measure", Name: "Measure", RecordDir: t.TempDir(), RTSPUrl: url}
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(want+2)*time.Duration(seconds+15)*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- recordContinuousSession(ctx, cam, seconds) }()

	seen := map[string]time.Time{}
	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()
	collecting := true
	for collecting {
		select {
		case err := <-done:
			t.Fatalf("recorder ended before %d files were published: %v", want, err)
		case <-ticker.C:
			files, _ := filepath.Glob(filepath.Join(cam.RecordDir, "*", "*.mp4"))
			now := time.Now()
			for _, file := range files {
				if _, ok := seen[file]; !ok {
					seen[file] = now
				}
			}
			if len(seen) >= want {
				collecting = false
			}
		}
	}
	cancel()
	<-done

	type fileRow struct {
		name       string
		start, end time.Time
		length     float64
		seen       time.Time
		partial    bool
	}
	files, _ := filepath.Glob(filepath.Join(cam.RecordDir, "*", "*.mp4"))
	var full []fileRow
	partials := 0
	for _, file := range files {
		stamp, err := parseStampedName(filepath.Base(file))
		if err != nil {
			t.Fatalf("published file has no stamped name: %s", filepath.Base(file))
		}
		length, err := measureFileDuration(file)
		if err != nil {
			t.Fatalf("published file is not readable: %s: %v", filepath.Base(file), err)
		}
		if strings.HasSuffix(file, "_partial.mp4") {
			partials++
			continue
		}
		full = append(full, fileRow{name: filepath.Base(file), start: stamp.Start, end: stamp.End, length: length, seen: seen[file]})
	}
	sort.Slice(full, func(i, j int) bool { return full[i].start.Before(full[j].start) })
	if len(full) < 2 {
		t.Fatalf("need at least two full files, got %d", len(full))
	}

	var lengths, overlaps, drifts []float64
	unrecorded := 0.0
	var table strings.Builder
	for i, row := range full {
		lengths = append(lengths, row.length)
		overlapText, driftText := "-", "-"
		if i > 0 {
			overlap := full[i-1].end.Sub(row.start).Seconds()
			drift := row.seen.Sub(full[i-1].seen).Seconds() - row.length
			overlaps = append(overlaps, overlap)
			drifts = append(drifts, drift)
			unrecorded += drift
			overlapText, driftText = fmt.Sprintf("%.0f", overlap), fmt.Sprintf("%.3f", drift)
			if overlap < 0 || overlap > 1.0001 {
				t.Errorf("stamped names of consecutive files must overlap by 0 or 1 s, got %.3f s at file %d", overlap, i+1)
			}
		}
		fmt.Fprintf(&table, "| %d | %s | %s | %.3f | %s | %s |\n", i+1, row.start.Format("15:04:05"), row.end.Format("15:04:05"), row.length, overlapText, driftText)
	}

	var report strings.Builder
	fmt.Fprintf(&report, "### %s\n\n", title)
	fmt.Fprintf(&report, "Real recordContinuousSession, segment time %d s, %d full files and %d partial. Seconds.\n\n", seconds, len(full), partials)
	report.WriteString("| Measure | min / median / max |\n|---|---|\n")
	fmt.Fprintf(&report, "| File length (target %d s, cut at the next keyframe) | %s |\n", seconds, measureStats(lengths))
	fmt.Fprintf(&report, "| Name overlap with the previous file | %s |\n", measureStats(overlaps))
	fmt.Fprintf(&report, "| Wall time between two files appearing minus the later file's length | %s |\n", measureStats(drifts))
	fmt.Fprintf(&report, "\nUnrecorded time over %d boundaries (sum of the last measure): %.3f s\n\n", len(drifts), unrecorded)
	report.WriteString("| File | Stamped start | Stamped end | Length | Name overlap | Wall minus length |\n|---|---|---|---|---|---|\n")
	report.WriteString(table.String())

	t.Log("\n" + report.String())
	if path := os.Getenv("SIMPLENVR_MEASURE_REPORT"); path != "" {
		if err := os.WriteFile(path, []byte(report.String()+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
}
