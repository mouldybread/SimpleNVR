package main

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"testing"
	"time"
)

// ST5 overhead measurement (docs/specs/instrumentation.md). It runs the real sampler tick against the real /proc
// and cgroup files of the machine it runs on, writing to a temporary folder, and reports what one tick costs in
// CPU and in bytes written. The spec's limits are under 0.5 percent of one core and about 1 KB a minute at the
// default interval; the checks here are the limit for CPU and twice the target for writes.
//
// It only runs when SIMPLENVR_STATS_OVERHEAD=1, so the normal test run is not slowed or made noisy by a timing
// check. The stats acceptance workflow sets it.

const (
	resStatOverheadEnv         = "SIMPLENVR_STATS_OVERHEAD"
	resStatOverheadReportEnv   = "SIMPLENVR_STATS_OVERHEAD_REPORT"
	resStatOverheadTicks       = 300
	resStatOverheadMaxFraction = 0.005
	resStatOverheadMaxPerMin   = 2048.0
)

func resStatOverheadCPUTime(t *testing.T) time.Duration {
	t.Helper()
	var usage syscall.Rusage
	if err := syscall.Getrusage(syscall.RUSAGE_SELF, &usage); err != nil {
		t.Fatalf("getrusage: %v", err)
	}
	return time.Duration(usage.Utime.Nano() + usage.Stime.Nano())
}

func TestResStatSamplerOverhead(t *testing.T) {
	if os.Getenv(resStatOverheadEnv) != "1" {
		t.Skip("set SIMPLENVR_STATS_OVERHEAD=1 to measure the sampler")
	}
	if runtime.GOOS != "linux" {
		t.Skip("the sampler reads Linux files")
	}
	root := t.TempDir()
	s := newResStatSampler()
	s.dir = filepath.Join(root, "stats")
	s.fsPath = root
	s.logf = t.Logf
	s.counters = resStatEnableCounters()
	defer resStatDisableCounters()

	// A fixed time in the middle of a day, one second apart, so the run cannot cross a UTC midnight.
	base := time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC)
	s.begin(base)
	runtime.GC()
	cpuBefore := resStatOverheadCPUTime(t)
	wallBefore := time.Now()
	for i := 1; i <= resStatOverheadTicks; i++ {
		s.tick(base.Add(time.Duration(i) * time.Second))
	}
	cpu := resStatOverheadCPUTime(t) - cpuBefore
	wall := time.Since(wallBefore)

	rawInfo, err := os.Stat(resStatRawPath(s.dir, base))
	if err != nil {
		t.Fatalf("no raw file was written: %v", err)
	}
	stateInfo, err := os.Stat(filepath.Join(s.dir, "state.json"))
	if err != nil {
		t.Fatalf("no state file was written: %v", err)
	}

	cpuPerTick := cpu / resStatOverheadTicks
	wallPerTick := wall / resStatOverheadTicks
	fraction := cpuPerTick.Seconds() / resStatInterval.Seconds()
	rowBytes := float64(rawInfo.Size()) / resStatOverheadTicks
	bytesPerTick := rowBytes + float64(stateInfo.Size())
	bytesPerMinute := bytesPerTick * float64(time.Minute) / float64(resStatInterval)

	report := fmt.Sprintf("## Sampler overhead (%d ticks against this machine's real /proc and cgroup files)\n\n"+
		"| Figure | Measured | Limit |\n| --- | --- | --- |\n"+
		"| CPU per tick | %s | |\n"+
		"| Wall time per tick | %s | |\n"+
		"| Share of one core at %s between samples | %.4f%% | %.1f%% |\n"+
		"| Raw row size | %.0f bytes | |\n"+
		"| State file size (rewritten every tick) | %d bytes | |\n"+
		"| Written per minute at %s between samples | %.0f bytes | %.0f bytes (target about 1024) |\n",
		resStatOverheadTicks, cpuPerTick, wallPerTick, resStatInterval, fraction*100, resStatOverheadMaxFraction*100,
		rowBytes, stateInfo.Size(), resStatInterval, bytesPerMinute, resStatOverheadMaxPerMin)
	t.Log("\n" + report)
	if path := os.Getenv(resStatOverheadReportEnv); path != "" {
		if err := os.WriteFile(path, []byte(report), 0o644); err != nil {
			t.Errorf("write report: %v", err)
		}
	}

	if fraction >= resStatOverheadMaxFraction {
		t.Errorf("the sampler uses %.4f%% of one core at the default interval; the limit is %.1f%%", fraction*100, resStatOverheadMaxFraction*100)
	}
	if bytesPerMinute >= resStatOverheadMaxPerMin {
		t.Errorf("the sampler writes %.0f bytes a minute at the default interval; the limit is %.0f", bytesPerMinute, resStatOverheadMaxPerMin)
	}
}
