package main

import (
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func TestResStatSamplerThresholds(t *testing.T) {
	th := resStatSamplerThresholds()
	want := resStatDefaultThresholds
	want.CeilingMarginPoints = 0
	if th != want {
		t.Fatalf("only the ceiling margin may differ from the defaults: %+v", th)
	}
	samples := resStatSamplesFor(10, func(i int, s *resStatSample) { s.set("fs_used_pct", 79) })
	held := resStatDerived{FSUsedPctMax: resStatFloatPtr(79)}
	build := func(ceiling int) resStatDaySummary {
		return buildResStatDaySummary(resStatSummaryInput{
			Day: resStatTestDay, Samples: samples, IntervalSeconds: 60, FilesystemCeiling: ceiling, Thresholds: th,
			Prior: []resStatDaySummary{resStatPriorDay(1, held), resStatPriorDay(2, held)},
		})
	}
	if resStatHasWarning(build(80), "fs_used_pct") {
		t.Error("79 percent under an 80 percent ceiling is what the pruner holds, so it must not warn")
	}
	if !resStatHasWarning(build(79), "fs_used_pct") {
		t.Error("three days at the ceiling means pruning is not holding it, so it must warn")
	}
}

func TestResStatSamplerUsesThePrunersUsedPercent(t *testing.T) {
	f := newResStatFixture(t)
	clock := time.Date(2026, 12, 18, 1, 0, 0, 0, time.UTC)
	var logs []string
	s := f.sampler(&clock, &logs)
	s.usedPct = func(string) (float64, error) { return 42.5, nil }
	f.setCounters(t, 1, 1)
	s.begin(clock)
	clock = clock.Add(time.Minute)
	s.tick(clock)
	s.usedPct = func(string) (float64, error) { return 0, errors.New("unreadable") }
	clock = clock.Add(time.Minute)
	s.tick(clock)
	rows, _, err := readResStatRaw(filepath.Join(f.dir, "raw", "20261218.csv"))
	if err != nil || len(rows) != 2 {
		t.Fatalf("rows: %d, %v", len(rows), err)
	}
	if rows[0].Values["fs_used_pct"] != 42.5 {
		t.Errorf("the pruner's figure should be used: %v", rows[0].Values["fs_used_pct"])
	}
	if v, ok := rows[1].Values["fs_used_pct"]; !ok || v < 0 || v > 100 {
		t.Errorf("when the pruner's figure cannot be read the sampler's own is used: %v %v", v, ok)
	}
}

func TestResStatNewSamplerIsWired(t *testing.T) {
	s := newResStatSampler()
	if s.ceiling == nil || s.usedPct == nil || s.now == nil || s.readRuntime == nil || s.logf == nil {
		t.Fatal("the application sampler is missing a source")
	}
	if s.interval != time.Minute || s.procRoot != "/proc" || s.cgroupRoot != "/sys/fs/cgroup" || s.fsPath != recordingsRoot {
		t.Fatalf("unexpected defaults: %+v", s)
	}
	if s.ceiling() != recordingFilesystemCeiling.get() {
		t.Fatal("the ceiling must be the live setting")
	}
}
