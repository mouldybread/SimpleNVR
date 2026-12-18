package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type resStatFixture struct {
	root string
	proc string
	cg   string
	dir  string
	pid  int
}

func newResStatFixture(t *testing.T) resStatFixture {
	t.Helper()
	root := t.TempDir()
	f := resStatFixture{root: root, proc: filepath.Join(root, "proc"), cg: filepath.Join(root, "cg"), dir: filepath.Join(root, "stats"), pid: 100}
	for _, p := range []string{filepath.Join(f.proc, "100", "fd"), filepath.Join(f.proc, "net"), f.cg} {
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	limits := "Limit                     Soft Limit           Hard Limit           Units\nMax open files            1024                 1024                 files\n"
	if err := os.WriteFile(filepath.Join(f.proc, "100", "limits"), []byte(limits), 0o644); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		if err := os.WriteFile(filepath.Join(f.proc, "100", "fd", fmt.Sprint(i)), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return f
}

func (f resStatFixture) setCounters(t *testing.T, wchar, rx int) {
	t.Helper()
	io := fmt.Sprintf("rchar: 1\nwchar: %d\nsyscr: 1\nsyscw: 1\nread_bytes: 0\nwrite_bytes: 0\ncancelled_write_bytes: 0\n", wchar)
	if err := os.WriteFile(filepath.Join(f.proc, "100", "io"), []byte(io), 0o644); err != nil {
		t.Fatal(err)
	}
	net := "Inter-|   Receive\n face |bytes packets\n    lo: 5 1 0 0 0 0 0 0 5 1 0 0 0 0 0 0\n  eth0: " + fmt.Sprintf("%d 1 0 0 0 0 0 0 %d 1 0 0 0 0 0 0\n", rx, rx/2)
	if err := os.WriteFile(filepath.Join(f.proc, "net", "dev"), []byte(net), 0o644); err != nil {
		t.Fatal(err)
	}
}

func (f resStatFixture) sampler(clock *time.Time, logs *[]string) *resStatSampler {
	return &resStatSampler{
		dir:         f.dir,
		procRoot:    f.proc,
		cgroupRoot:  f.cg,
		fsPath:      f.root,
		pid:         f.pid,
		interval:    time.Minute,
		now:         func() time.Time { return *clock },
		readRuntime: func() resStatRuntime { return resStatRuntime{HeapInuse: 1000, HeapObjects: 10, Goroutines: 7} },
		logf:        func(format string, args ...any) { *logs = append(*logs, fmt.Sprintf(format, args...)) },
		counters:    &resStatCounterSet{},
	}
}

func TestResStatBuildSample(t *testing.T) {
	t0 := time.Date(2026, 12, 18, 1, 0, 0, 0, time.UTC)
	prev := resStatReadings{At: t0, HasIO: true, IO: resStatIOSample{Self: resStatProcIO{Wchar: 100}}, HasNet: true, Net: resStatNet{RxBytes: 1000}, Runtime: resStatRuntime{GCCycles: 5, GCPauseNs: 100}}
	cur := resStatReadings{At: t0.Add(time.Minute), HasIO: true, IO: resStatIOSample{Self: resStatProcIO{Wchar: 400}}, HasNet: true, Net: resStatNet{RxBytes: 1600}, Runtime: resStatRuntime{GCCycles: 7, GCPauseNs: 250, Goroutines: 9}}
	snap := resStatCounterSnapshot{
		PubCount: 2, PubBytes: 500,
		PubTiming:        resStatTimingSummary{Count: 2, P50: 20 * time.Millisecond, P95: 80 * time.Millisecond, Max: 90 * time.Millisecond},
		RestartsByCamera: map[string]uint64{"b": 2, "a": 1},
	}
	got := resStatBuildSample(prev, cur, true, snap)
	want := map[string]float64{"interval_s": 60, "io_wchar": 300, "net_rx_bytes": 600, "go_gc_cycles": 2, "go_gc_pause_ns": 150, "pub_count": 2, "pub_bytes": 500, "pub_failed": 0, "pub_ms_p50": 20, "pub_ms_p95": 80, "pub_ms_max": 90, "go_goroutines": 9}
	for name, value := range want {
		if v, ok := got.Values[name]; !ok || v != value {
			t.Errorf("%s = %v (present %v), want %v", name, v, ok, value)
		}
	}
	for _, name := range []string{"cg_cpu_usec", "cg_mem_current", "http_timeline_ms_p95", "http_export_ms_p95", "psi_io_some_avg60", "fs_used_pct", "fds_open"} {
		if _, ok := got.Values[name]; ok {
			t.Errorf("%s should be absent: its source was not read", name)
		}
	}
	if got.Cameras != "a:1;b:2" {
		t.Errorf("cameras: %q", got.Cameras)
	}

	cur.IO.Self.Wchar = 50
	if v := resStatBuildSample(prev, cur, true, snap).Values["io_wchar"]; v != 50 {
		t.Errorf("a counter that went down should report the new value, got %v", v)
	}

	first := resStatBuildSample(resStatReadings{}, cur, false, snap)
	if _, ok := first.Values["interval_s"]; ok {
		t.Error("no previous reading means no interval")
	}
	if _, ok := first.Values["io_wchar"]; ok {
		t.Error("no previous reading means no change")
	}
	if v, ok := first.Values["go_goroutines"]; !ok || v != 9 {
		t.Errorf("gauges are written without a previous reading: %v %v", v, ok)
	}
}

func TestResStatBuildSampleSourcesLostBetweenReadings(t *testing.T) {
	t0 := time.Date(2026, 12, 18, 1, 0, 0, 0, time.UTC)
	prev := resStatReadings{At: t0, HasIO: true, HasNet: true}
	cur := resStatReadings{At: t0.Add(time.Minute)}
	got := resStatBuildSample(prev, cur, true, resStatCounterSnapshot{})
	for _, name := range []string{"io_wchar", "net_rx_bytes", "net_tx_bytes"} {
		if _, ok := got.Values[name]; ok {
			t.Errorf("%s must be absent when a reading is missing", name)
		}
	}
}

func TestResStatFS(t *testing.T) {
	fs, err := collectResStatFS(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if fs.UsedPct < 0 || fs.UsedPct > 100 {
		t.Fatalf("used percent out of range: %v", fs.UsedPct)
	}
	if _, err := collectResStatFS(filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Fatal("a missing path must be an error")
	}
}

func TestResStatEnvironment(t *testing.T) {
	t.Setenv(resStatEnvEnable, "")
	if resStatEnabled() {
		t.Fatal("statistics must be off by default")
	}
	for _, value := range []string{"0", "true", "yes", "2"} {
		t.Setenv(resStatEnvEnable, value)
		if resStatEnabled() {
			t.Errorf("%q must not turn statistics on", value)
		}
	}
	t.Setenv(resStatEnvEnable, "1")
	if !resStatEnabled() {
		t.Fatal("1 turns statistics on")
	}
	t.Setenv(resStatEnvDir, "")
	if resStatDirFromEnv() != "/recordings/.stats" {
		t.Fatalf("default folder: %s", resStatDirFromEnv())
	}
	t.Setenv(resStatEnvDir, "/elsewhere")
	if resStatDirFromEnv() != "/elsewhere" {
		t.Fatal("folder override ignored")
	}
}

func TestResStatSamplerDayRollover(t *testing.T) {
	f := newResStatFixture(t)
	clock := time.Date(2026, 12, 17, 23, 58, 0, 0, time.UTC)
	var logs []string
	s := f.sampler(&clock, &logs)
	f.setCounters(t, 1000, 5000)
	s.begin(clock)
	steps := []struct {
		at    time.Time
		wchar int
		rx    int
	}{
		{time.Date(2026, 12, 17, 23, 59, 0, 0, time.UTC), 2000, 6000},
		{time.Date(2026, 12, 18, 0, 0, 0, 0, time.UTC), 3000, 7000},
		{time.Date(2026, 12, 18, 0, 1, 0, 0, time.UTC), 4000, 8000},
	}
	for _, step := range steps {
		clock = step.at
		f.setCounters(t, step.wchar, step.rx)
		s.tick(clock)
	}

	if _, err := os.Stat(filepath.Join(f.dir, "raw", "20261217.csv")); !os.IsNotExist(err) {
		t.Fatalf("the finished day's raw file must be deleted: %v", err)
	}
	today, skipped, err := readResStatRaw(filepath.Join(f.dir, "raw", "20261218.csv"))
	if err != nil || skipped != 0 || len(today) != 2 {
		t.Fatalf("today's raw file should stay with 2 rows: %d, %d, %v", len(today), skipped, err)
	}
	prior := readResStatPriorDailies(f.dir, time.Date(2026, 12, 18, 0, 0, 0, 0, time.UTC), 7)
	if len(prior) != 1 || prior[0].Date != "20261217" || prior[0].Samples != 1 {
		t.Fatalf("daily summary: %+v", prior)
	}
	m := prior[0].Metrics
	if m["io_wchar"].Sum != 1000 || m["net_rx_bytes"].Sum != 1000 || m["fds_open"].Max != 3 || m["go_goroutines"].Max != 7 {
		t.Fatalf("summary figures: %+v", m)
	}
	if v := m["fs_used_pct"].Max; v < 0 || v > 100 || m["fs_used_pct"].Samples != 1 {
		t.Fatalf("filesystem figure: %+v", m["fs_used_pct"])
	}
	if d := prior[0].Derived.WriteAmplification; d == nil || !resStatNear(*d, 1) {
		t.Fatalf("write amplification: %v", d)
	}
	rows, err := readResStatHistory(f.dir)
	if err != nil || len(rows) != 1 || rows[0][0] != "20261217" {
		t.Fatalf("history: %v, %v", rows, err)
	}
	state, err := readResStatState(f.dir)
	if err != nil || state.LastDay != "20261218" || !state.LastSample.Equal(steps[2].at) || !state.AppStart.Equal(time.Date(2026, 12, 17, 23, 58, 0, 0, time.UTC)) {
		t.Fatalf("state: %+v, %v", state, err)
	}
	if len(logs) != 0 {
		t.Fatalf("a clean run should log nothing: %v", logs)
	}
}

func TestResStatSamplerLeftoverDayAtStart(t *testing.T) {
	f := newResStatFixture(t)
	yesterday := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	for i := 0; i < 3; i++ {
		sample := resStatSample{Time: yesterday.Add(time.Duration(i) * time.Minute)}
		sample.set("go_goroutines", 5)
		if err := appendResStatSample(f.dir, sample); err != nil {
			t.Fatal(err)
		}
	}
	clock := time.Date(2026, 12, 18, 0, 5, 0, 0, time.UTC)
	var logs []string
	s := f.sampler(&clock, &logs)
	f.setCounters(t, 1, 1)
	s.begin(clock)
	if _, err := os.Stat(filepath.Join(f.dir, "raw", "20261217.csv")); !os.IsNotExist(err) {
		t.Fatal("a day left from before the start must be summarised and removed")
	}
	if prior := readResStatPriorDailies(f.dir, clock, 7); len(prior) != 1 || prior[0].Samples != 3 {
		t.Fatalf("leftover day summary: %+v", prior)
	}
}

func TestResStatSamplerStaleRawCapAndRetry(t *testing.T) {
	f := newResStatFixture(t)
	rawDir := filepath.Join(f.dir, "raw")
	if err := os.MkdirAll(rawDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"20261201.csv", "20261217.csv"} {
		if err := os.WriteFile(filepath.Join(rawDir, name), []byte("junk\n1\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	clock := time.Date(2026, 12, 18, 0, 5, 0, 0, time.UTC)
	var logs []string
	s := f.sampler(&clock, &logs)
	f.setCounters(t, 1, 1)
	s.begin(clock)
	if _, err := os.Stat(filepath.Join(rawDir, "20261201.csv")); !os.IsNotExist(err) {
		t.Fatal("a raw file older than the cap must be removed even if it could not be summarised")
	}
	if _, err := os.Stat(filepath.Join(rawDir, "20261217.csv")); err != nil {
		t.Fatal("a recent day that failed is kept for another try")
	}
	if !s.retry {
		t.Fatal("a failed day should be retried on the next tick")
	}
	joined := strings.Join(logs, "\n")
	if !strings.Contains(joined, "20261201") || !strings.Contains(joined, "20261217") {
		t.Fatalf("each failed day should be logged once: %q", joined)
	}
	before := len(logs)
	clock = clock.Add(time.Minute)
	f.setCounters(t, 2, 2)
	s.tick(clock)
	if len(logs) != before {
		t.Fatalf("a repeated failure must not be logged again: %v", logs[before:])
	}
}

func TestResStatSamplerMissingSources(t *testing.T) {
	f := newResStatFixture(t)
	clock := time.Date(2026, 12, 18, 1, 0, 0, 0, time.UTC)
	var logs []string
	s := f.sampler(&clock, &logs)
	s.procRoot = filepath.Join(f.root, "no-proc")
	s.begin(clock)
	clock = clock.Add(time.Minute)
	s.tick(clock)
	rows, _, err := readResStatRaw(filepath.Join(f.dir, "raw", "20261218.csv"))
	if err != nil || len(rows) != 1 {
		t.Fatalf("a row must still be written: %d, %v", len(rows), err)
	}
	if _, ok := rows[0].Values["go_goroutines"]; !ok {
		t.Error("the runtime figures are still available")
	}
	for _, name := range []string{"io_wchar", "net_rx_bytes", "fds_open", "fds_limit"} {
		if _, ok := rows[0].Values[name]; ok {
			t.Errorf("%s must be absent without /proc", name)
		}
	}
}

func TestResStatSamplerSurvivesPanic(t *testing.T) {
	f := newResStatFixture(t)
	clock := time.Date(2026, 12, 18, 1, 0, 0, 0, time.UTC)
	var logs []string
	s := f.sampler(&clock, &logs)
	f.setCounters(t, 1, 1)
	s.begin(clock)
	s.readRuntime = func() resStatRuntime { panic("boom") }
	clock = clock.Add(time.Minute)
	s.tick(clock)
	if !strings.Contains(strings.Join(logs, "\n"), "boom") {
		t.Fatalf("the panic should be logged: %v", logs)
	}
}

func TestResStatGaps(t *testing.T) {
	base := time.Date(2026, 12, 18, 0, 0, 0, 0, time.UTC)
	samples := []resStatSample{{Time: base.Add(10 * time.Minute)}, {Time: base}, {Time: base.Add(time.Minute)}, {Time: base.Add(2 * time.Minute)}, {Time: base.Add(11 * time.Minute)}}
	if got := resStatGaps(samples, 3*time.Minute); got != 1 {
		t.Fatalf("want 1 gap, got %d", got)
	}
	if resStatGaps(nil, time.Minute) != 0 {
		t.Fatal("no samples, no gaps")
	}
}
