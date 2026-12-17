package main

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

var resStatTestDay = time.Date(2026, 12, 18, 0, 0, 0, 0, time.UTC)

func resStatNear(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

func resStatSamplesFor(n int, fill func(i int, s *resStatSample)) []resStatSample {
	out := make([]resStatSample, n)
	for i := range out {
		out[i].Time = resStatTestDay.Add(time.Duration(i) * time.Minute)
		fill(i, &out[i])
	}
	return out
}

func resStatBuild(samples []resStatSample, prior ...resStatDaySummary) resStatDaySummary {
	return buildResStatDaySummary(resStatSummaryInput{Day: resStatTestDay, Samples: samples, IntervalSeconds: 60, Prior: prior})
}

func resStatHasWarning(s resStatDaySummary, metric string) bool {
	for _, w := range s.Warnings {
		if w.Metric == metric {
			return true
		}
	}
	return false
}

func resStatPriorDay(daysBefore int, derived resStatDerived) resStatDaySummary {
	return resStatDaySummary{Date: resStatTestDay.AddDate(0, 0, -daysBefore).Format("20060102"), Derived: derived}
}

func TestResStatMetricFigures(t *testing.T) {
	summary := resStatBuild(resStatSamplesFor(100, func(i int, s *resStatSample) { s.set("io_wchar", float64(i+1)) }))
	m, ok := summary.Metrics["io_wchar"]
	if !ok || m.Samples != 100 || m.Sum != 5050 || m.Min != 1 || m.Mean != 50.5 || m.P95 != 95 || m.Max != 100 {
		t.Fatalf("io_wchar figures: %+v", m)
	}
	if _, ok := summary.Metrics["io_rchar"]; ok {
		t.Error("a column with no values must have no metric")
	}
	if summary.Samples != 100 || summary.ExpectedSamples != 1440 || summary.Date != "20261218" {
		t.Errorf("day header: %+v", summary)
	}
}

func TestResStatDerivedFigures(t *testing.T) {
	summary := resStatBuild(resStatSamplesFor(10, func(i int, s *resStatSample) {
		s.set("interval_s", 60)
		s.set("net_rx_bytes", 1000)
		s.set("io_wchar", 2000)
		s.set("pub_bytes", 950)
		s.set("cg_cpu_usec", 60e6)
	}))
	d := summary.Derived
	if d.NetRxBytes == nil || *d.NetRxBytes != 10000 {
		t.Fatalf("net rx: %v", d.NetRxBytes)
	}
	if d.WriteAmplification == nil || !resStatNear(*d.WriteAmplification, 2) {
		t.Errorf("write amplification: %v", d.WriteAmplification)
	}
	if d.IngestRatio == nil || !resStatNear(*d.IngestRatio, 0.95) {
		t.Errorf("ingest ratio: %v", d.IngestRatio)
	}
	if d.AvgCores == nil || !resStatNear(*d.AvgCores, 1) {
		t.Errorf("average cores: %v", d.AvgCores)
	}
	if summary.Status != "ok" || summary.Warnings == nil || len(summary.Warnings) != 0 {
		t.Errorf("a quiet day should be ok with an empty warning list: %+v", summary)
	}
}

func TestResStatMissingSourcesGiveMissingFigures(t *testing.T) {
	summary := resStatBuild(resStatSamplesFor(10, func(i int, s *resStatSample) { s.set("io_wchar", 2000) }))
	d := summary.Derived
	if d.NetRxBytes != nil || d.WriteAmplification != nil || d.IngestRatio != nil || d.AvgCores != nil || d.DirtyGrowing != nil {
		t.Fatalf("figures without sources must be nil: %+v", d)
	}
	if summary.Status != "ok" || len(summary.Warnings) != 0 {
		t.Fatalf("a day with nothing to judge is ok: %+v", summary)
	}
	empty := resStatBuild(nil)
	if empty.Status != "ok" || empty.Samples != 0 || len(empty.Metrics) != 0 {
		t.Fatalf("empty day: %+v", empty)
	}
}

func TestResStatIgnoresOtherDaysAndSorts(t *testing.T) {
	samples := []resStatSample{
		{Time: resStatTestDay.Add(2 * time.Minute)},
		{Time: resStatTestDay.Add(-time.Minute)},
		{Time: resStatTestDay.Add(24 * time.Hour)},
		{Time: resStatTestDay.Add(time.Minute)},
	}
	samples[0].set("go_heap_inuse", 300)
	samples[3].set("go_heap_inuse", 100)
	samples[1].set("go_heap_inuse", 9999)
	samples[2].set("go_heap_inuse", 9999)
	summary := resStatBuild(samples)
	if summary.Samples != 2 || summary.Metrics["go_heap_inuse"].Max != 300 {
		t.Fatalf("other days leaked in: %+v", summary)
	}
	if summary.Derived.HeapEndOverStart == nil || !resStatNear(*summary.Derived.HeapEndOverStart, 3) {
		t.Fatalf("heap end over start should use time order: %v", summary.Derived.HeapEndOverStart)
	}
}

func TestResStatWarningRules(t *testing.T) {
	const rx = 1000.0
	cases := []struct {
		name   string
		metric string
		fill   func(i int, s *resStatSample)
		want   bool
	}{
		{"write amplification high", "write_amplification", func(i int, s *resStatSample) { s.set("net_rx_bytes", rx); s.set("io_wchar", 3*rx) }, true},
		{"write amplification fine", "write_amplification", func(i int, s *resStatSample) { s.set("net_rx_bytes", rx); s.set("io_wchar", 2*rx) }, false},
		{"ingest low", "ingest_ratio", func(i int, s *resStatSample) { s.set("net_rx_bytes", rx); s.set("pub_bytes", 500) }, true},
		{"ingest fine", "ingest_ratio", func(i int, s *resStatSample) { s.set("net_rx_bytes", rx); s.set("pub_bytes", 990) }, false},
		{"publish slow", "pub_ms_p95", func(i int, s *resStatSample) { s.set("pub_ms_p95", 1500) }, true},
		{"publish fast", "pub_ms_p95", func(i int, s *resStatSample) { s.set("pub_ms_p95", 500) }, false},
		{"publish failed", "pub_failed", func(i int, s *resStatSample) { s.set("pub_failed", float64(i%2)) }, true},
		{"publish none failed", "pub_failed", func(i int, s *resStatSample) { s.set("pub_failed", 0) }, false},
		{"queue refused", "pub_queue_refused", func(i int, s *resStatSample) { s.set("pub_queue_refused", float64(i%2)) }, true},
		{"oom kill", "cg_oom_kill", func(i int, s *resStatSample) { s.set("cg_oom_kill", float64(i/9)) }, true},
		{"io pressure sustained", "psi_io_some_avg60", func(i int, s *resStatSample) { s.set("psi_io_some_avg60", 30) }, true},
		{"io pressure low", "psi_io_some_avg60", func(i int, s *resStatSample) { s.set("psi_io_some_avg60", 5) }, false},
		// One spike of 50 in every 5-minute bucket and 0 elsewhere: the day mean is 10, but the mean of the
		// 5-minute peaks is 50, so this warns.
		{"io pressure one spike per bucket", "psi_io_some_avg60", func(i int, s *resStatSample) {
			if i%5 == 4 {
				s.set("psi_io_some_avg60", 50)
			} else {
				s.set("psi_io_some_avg60", 0)
			}
		}, true},
		// One spike in one bucket out of eight: the mean of the peaks is 6.25, so this does not warn.
		{"io pressure one spike in the day", "psi_io_some_avg60", func(i int, s *resStatSample) {
			if i == 4 {
				s.set("psi_io_some_avg60", 50)
			} else {
				s.set("psi_io_some_avg60", 0)
			}
		}, false},
		{"io full high", "psi_io_full_avg60", func(i int, s *resStatSample) { s.set("psi_io_full_avg60", 3) }, true},
		{"io full low", "psi_io_full_avg60", func(i int, s *resStatSample) { s.set("psi_io_full_avg60", 1) }, false},
		{"dirty grows", "cg_mem_file_dirty", func(i int, s *resStatSample) { s.set("cg_mem_file_dirty", float64(i)*(1<<20)) }, true},
		{"dirty flat", "cg_mem_file_dirty", func(i int, s *resStatSample) { s.set("cg_mem_file_dirty", 5<<20) }, false},
		{"descriptors high", "fds_open", func(i int, s *resStatSample) { s.set("fds_open", 800); s.set("fds_limit", 1000) }, true},
		{"descriptors fine", "fds_open", func(i int, s *resStatSample) { s.set("fds_open", 500); s.set("fds_limit", 1000) }, false},
		{"restarts over ten", "recorder_restarts:camA", func(i int, s *resStatSample) {
			if i < 2 {
				s.Cameras = "camA:6"
			}
		}, true},
		{"restarts exactly ten", "recorder_restarts:camA", func(i int, s *resStatSample) {
			if i < 2 {
				s.Cameras = "camA:5"
			}
		}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			summary := resStatBuild(resStatSamplesFor(40, tc.fill))
			if got := resStatHasWarning(summary, tc.metric); got != tc.want {
				t.Fatalf("warning %s = %v, want %v; warnings: %+v", tc.metric, got, tc.want, summary.Warnings)
			}
			if (summary.Status == "warn") != (len(summary.Warnings) > 0) {
				t.Fatalf("status %q does not match warnings %+v", summary.Status, summary.Warnings)
			}
		})
	}
}

func TestResStatDirtyNeedsEightSamples(t *testing.T) {
	if resStatDirtyGrowing([]float64{1, 2, 3, 4, 5, 6, 7}, 0) != nil {
		t.Fatal("fewer than 8 samples must give no answer")
	}
	if got := resStatDirtyGrowing([]float64{1, 1, 2, 2, 3, 3, 4, 4}, 0); got == nil || !*got {
		t.Fatal("a steady rise should be growing")
	}
	if got := resStatDirtyGrowing([]float64{1, 1, 2, 2, 3, 3, 4, 4}, 100); got == nil || *got {
		t.Fatal("a rise smaller than the minimum is not growth")
	}
}

func TestResStatRulesNeedingHistory(t *testing.T) {
	fill := func(set func(s *resStatSample)) []resStatSample {
		return resStatSamplesFor(10, func(i int, s *resStatSample) { set(s) })
	}
	rxDay := func(v float64) []resStatSample { return fill(func(s *resStatSample) { s.set("net_rx_bytes", v) }) }
	rxPrior := func(n int) []resStatDaySummary {
		var out []resStatDaySummary
		for i := 1; i <= n; i++ {
			out = append(out, resStatPriorDay(i, resStatDerived{NetRxBytes: resStatFloatPtr(1000)}))
		}
		return out
	}
	// Each of the 10 samples adds v, so the day total is 10*v against a prior median of 1000.
	if s := resStatBuild(rxDay(130), rxPrior(4)...); !resStatHasWarning(s, "net_rx_bytes") {
		t.Error("30% above the median should warn")
	}
	if s := resStatBuild(rxDay(70), rxPrior(4)...); !resStatHasWarning(s, "net_rx_bytes") {
		t.Error("30% below the median should warn")
	}
	if s := resStatBuild(rxDay(110), rxPrior(4)...); resStatHasWarning(s, "net_rx_bytes") {
		t.Error("10% above the median should not warn")
	}
	if s := resStatBuild(rxDay(130), rxPrior(2)...); resStatHasWarning(s, "net_rx_bytes") {
		t.Error("two days of history is not enough to compare")
	}

	heapDay := fill(func(s *resStatSample) {})
	heapDay[0].set("go_heap_inuse", 100)
	heapDay[9].set("go_heap_inuse", 200)
	grown := resStatDerived{HeapEndOverStart: resStatFloatPtr(1.6)}
	flat := resStatDerived{HeapEndOverStart: resStatFloatPtr(1.0)}
	if s := resStatBuild(heapDay, resStatPriorDay(1, grown), resStatPriorDay(2, grown)); !resStatHasWarning(s, "go_heap_inuse") {
		t.Error("three days of growth running should warn")
	}
	if s := resStatBuild(heapDay, resStatPriorDay(1, grown), resStatPriorDay(2, flat)); resStatHasWarning(s, "go_heap_inuse") {
		t.Error("growth broken two days ago should not warn")
	}
	if s := resStatBuild(heapDay, resStatPriorDay(1, grown)); resStatHasWarning(s, "go_heap_inuse") {
		t.Error("a missing day breaks the run")
	}

	goDay := func(v float64) []resStatSample { return fill(func(s *resStatSample) { s.set("go_goroutines", v) }) }
	goPrior := []resStatDaySummary{
		resStatPriorDay(1, resStatDerived{GoroutinesMean: resStatFloatPtr(10)}),
		resStatPriorDay(2, resStatDerived{GoroutinesMean: resStatFloatPtr(10)}),
		resStatPriorDay(3, resStatDerived{GoroutinesMean: resStatFloatPtr(10)}),
	}
	if s := resStatBuild(goDay(20), goPrior...); !resStatHasWarning(s, "go_goroutines") {
		t.Error("double the median goroutines should warn")
	}
	if s := resStatBuild(goDay(12), goPrior...); resStatHasWarning(s, "go_goroutines") {
		t.Error("20% above the median goroutines should not warn")
	}

	coresDay := func(usec float64) []resStatSample {
		return fill(func(s *resStatSample) { s.set("interval_s", 60); s.set("cg_cpu_usec", usec) })
	}
	coresPrior := []resStatDaySummary{
		resStatPriorDay(1, resStatDerived{AvgCores: resStatFloatPtr(0.5)}),
		resStatPriorDay(2, resStatDerived{AvgCores: resStatFloatPtr(0.5)}),
		resStatPriorDay(3, resStatDerived{AvgCores: resStatFloatPtr(0.5)}),
	}
	if s := resStatBuild(coresDay(72e6), coresPrior...); !resStatHasWarning(s, "avg_cores") {
		t.Error("1.2 cores against a median of 0.5 should warn")
	}
	if s := resStatBuild(coresDay(30e6), coresPrior...); resStatHasWarning(s, "avg_cores") {
		t.Error("0.5 cores should not warn")
	}
}

func TestResStatFilesystemCeiling(t *testing.T) {
	samples := resStatSamplesFor(10, func(i int, s *resStatSample) { s.set("fs_used_pct", 89) })
	nearCeiling := resStatDerived{FSUsedPctMax: resStatFloatPtr(88.5)}
	build := func(ceiling int, prior ...resStatDaySummary) resStatDaySummary {
		return buildResStatDaySummary(resStatSummaryInput{Day: resStatTestDay, Samples: samples, IntervalSeconds: 60, Prior: prior, FilesystemCeiling: ceiling})
	}
	if s := build(90, resStatPriorDay(1, nearCeiling), resStatPriorDay(2, nearCeiling)); !resStatHasWarning(s, "fs_used_pct") {
		t.Error("three days within 2 points of the ceiling should warn")
	}
	if s := build(90, resStatPriorDay(1, nearCeiling)); resStatHasWarning(s, "fs_used_pct") {
		t.Error("two days is not enough")
	}
	if s := build(0, resStatPriorDay(1, nearCeiling), resStatPriorDay(2, nearCeiling)); resStatHasWarning(s, "fs_used_pct") {
		t.Error("an unknown ceiling must not warn")
	}
	if s := build(95, resStatPriorDay(1, nearCeiling), resStatPriorDay(2, nearCeiling)); resStatHasWarning(s, "fs_used_pct") {
		t.Error("6 points under the ceiling should not warn")
	}
}

func TestResStatParseCameras(t *testing.T) {
	got := parseResStatCameras("cam1:2;cam7:1; cam1:3 ;bad;x:y;:4;z:0")
	want := map[string]int{"cam1": 5, "cam7": 1}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	if len(parseResStatCameras("")) != 0 {
		t.Fatal("empty text has no cameras")
	}
}

func TestResStatMedianAndPercentile(t *testing.T) {
	if resStatMedian([]float64{3, 1, 2}) != 2 || resStatMedian([]float64{4, 1, 2, 3}) != 2.5 || resStatMedian(nil) != 0 {
		t.Fatal("median wrong")
	}
	if resStatPercentileValue([]float64{1, 2, 3, 4}, 95) != 4 || resStatPercentileValue(nil, 95) != 0 || resStatPercentileValue([]float64{7}, 95) != 7 {
		t.Fatal("percentile wrong")
	}
}

func TestResStatDailyFiles(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "stats")
	summary := resStatBuild(resStatSamplesFor(10, func(i int, s *resStatSample) {
		s.set("net_rx_bytes", 1000)
		s.set("io_wchar", 3000)
	}))
	if summary.Status != "warn" {
		t.Fatalf("setup: expected a warning day, got %+v", summary)
	}
	if err := writeResStatDaily(dir, summary); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "daily", "20261218.json.tmp")); !os.IsNotExist(err) {
		t.Fatalf("temporary file left behind: %v", err)
	}
	next := resStatTestDay.AddDate(0, 0, 1)
	prior := readResStatPriorDailies(dir, next, 7)
	if len(prior) != 1 || prior[0].Date != "20261218" || prior[0].Derived.WriteAmplification == nil || len(prior[0].Warnings) != 1 {
		t.Fatalf("round trip: %+v", prior)
	}
	data, err := os.ReadFile(filepath.Join(dir, "daily", "20261218.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !json.Valid(data) || strings.Contains(string(data), "NaN") {
		t.Fatalf("summary is not valid JSON: %s", data)
	}
	if err := writeResStatDaily(dir, resStatDaySummary{Date: "nonsense"}); err == nil {
		t.Fatal("a bad date must be refused")
	}

	// A corrupt file and a file whose date does not match its name are skipped.
	if err := os.WriteFile(filepath.Join(dir, "daily", "20261217.json"), []byte("{nope"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "daily", "20261216.json"), []byte(`{"date":"20250101"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if prior := readResStatPriorDailies(dir, next, 7); len(prior) != 1 {
		t.Fatalf("bad files should be skipped, got %d summaries", len(prior))
	}
}

func TestResStatPruneDailies(t *testing.T) {
	dir := t.TempDir()
	daily := filepath.Join(dir, "daily")
	if err := os.MkdirAll(daily, 0o755); err != nil {
		t.Fatal(err)
	}
	for day := 10; day <= 18; day++ {
		if err := os.WriteFile(filepath.Join(daily, fmt.Sprintf("202612%02d.json", day)), []byte("{}"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"notes.txt", "20261399.json"} {
		if err := os.WriteFile(filepath.Join(daily, name), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	removed, err := pruneResStatDailies(dir, 3)
	if err != nil || removed != 6 {
		t.Fatalf("removed %d, %v; want 6 (the 10th to the 15th)", removed, err)
	}
	for day := 10; day <= 18; day++ {
		_, statErr := os.Stat(filepath.Join(daily, fmt.Sprintf("202612%02d.json", day)))
		if kept := statErr == nil; kept != (day >= 16) {
			t.Errorf("day %d: kept=%v", day, kept)
		}
	}
	for _, name := range []string{"notes.txt", "20261399.json"} {
		if _, err := os.Stat(filepath.Join(daily, name)); err != nil {
			t.Errorf("%s should have been left alone", name)
		}
	}
	if removed, err := pruneResStatDailies(dir, 3); err != nil || removed != 0 {
		t.Fatalf("second run: %d, %v", removed, err)
	}
	if _, err := pruneResStatDailies(dir, 0); err == nil {
		t.Fatal("keeping 0 summaries must be refused")
	}
	if removed, err := pruneResStatDailies(filepath.Join(t.TempDir(), "none"), 3); err != nil || removed != 0 {
		t.Fatalf("missing folder: %d, %v", removed, err)
	}
}

func TestResStatHistory(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "stats")
	if rows, err := readResStatHistory(dir); err != nil || rows != nil {
		t.Fatalf("missing history: %v, %v", rows, err)
	}
	daySummary := func(date string, rx float64) resStatDaySummary {
		day, _ := time.Parse("20060102", date)
		return buildResStatDaySummary(resStatSummaryInput{
			Day:             day,
			IntervalSeconds: 60,
			Samples: []resStatSample{func() resStatSample {
				s := resStatSample{Time: day.Add(time.Minute)}
				s.set("net_rx_bytes", rx)
				s.set("io_wchar", rx*2)
				return s
			}()},
		})
	}
	for _, date := range []string{"20261216", "20261218", "20261217"} {
		if err := upsertResStatHistory(dir, daySummary(date, 1000), 120); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := readResStatHistory(dir)
	if err != nil || len(rows) != 3 || rows[0][0] != "20261216" || rows[2][0] != "20261218" {
		t.Fatalf("rows should be sorted by date: %v, %v", rows, err)
	}
	if err := upsertResStatHistory(dir, daySummary("20261217", 5000), 120); err != nil {
		t.Fatal(err)
	}
	rows, _ = readResStatHistory(dir)
	if len(rows) != 3 || rows[1][3] != "5000" || rows[1][4] != "10000" || rows[1][5] != "2.000" || rows[1][6] != "" {
		t.Fatalf("the same date should be replaced, with unavailable figures left empty: %v", rows[1])
	}
	if err := upsertResStatHistory(dir, daySummary("20261219", 1000), 2); err != nil {
		t.Fatal(err)
	}
	rows, _ = readResStatHistory(dir)
	if len(rows) != 2 || rows[0][0] != "20261218" || rows[1][0] != "20261219" {
		t.Fatalf("only the newest 2 days should remain: %v", rows)
	}
	lines := strings.Split(strings.TrimRight(readFileForTest(t, filepath.Join(dir, "history.csv")), "\n"), "\n")
	if len(lines) != 3 || lines[0] != strings.Join(resStatHistoryHeader, ",") {
		t.Fatalf("want a header and 2 rows, got %v", lines)
	}
	if err := upsertResStatHistory(dir, daySummary("20261219", 1), 0); err == nil {
		t.Fatal("keeping 0 rows must be refused")
	}
	if err := upsertResStatHistory(dir, resStatDaySummary{Date: "x"}, 5); err == nil {
		t.Fatal("a bad date must be refused")
	}
}

func TestResStatHistoryDropsDamagedRows(t *testing.T) {
	dir := t.TempDir()
	text := strings.Join(resStatHistoryHeader, ",") + "\n" +
		"20261216,ok,1,2,3,4,5,6,7,8,0\n" +
		"20261217,ok,1\n" +
		"garbage,ok,1,2,3,4,5,6,7,8,0\n"
	if err := os.WriteFile(filepath.Join(dir, "history.csv"), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	rows, err := readResStatHistory(dir)
	if err != nil || len(rows) != 1 || rows[0][0] != "20261216" {
		t.Fatalf("damaged rows should be dropped: %v, %v", rows, err)
	}
}

func readFileForTest(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}
