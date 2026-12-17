package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestResStatIntervalFromEnv(t *testing.T) {
	cases := []struct {
		in   string
		want time.Duration
		bad  bool
	}{
		{"", time.Minute, false},
		{"   ", time.Minute, false},
		{"60s", time.Minute, false},
		{"10s", 10 * time.Second, false},
		{"10m", 10 * time.Minute, false},
		{" 30s ", 30 * time.Second, false},
		{"1m30s", 90 * time.Second, false},
		{"9s", 0, true},
		{"11m", 0, true},
		{"0", 0, true},
		{"0s", 0, true},
		{"-30s", 0, true},
		{"60", 0, true},
		{"soon", 0, true},
		{"1h", 0, true},
	}
	for _, c := range cases {
		t.Run(fmt.Sprintf("%q", c.in), func(t *testing.T) {
			t.Setenv(resStatEnvInterval, c.in)
			got, err := resStatIntervalFromEnv()
			if c.bad {
				if err == nil || !strings.Contains(err.Error(), resStatEnvInterval) {
					t.Fatalf("want an error that names the variable, got %v, %v", got, err)
				}
				return
			}
			if err != nil || got != c.want {
				t.Fatalf("got %v, %v; want %v", got, err, c.want)
			}
		})
	}
}

func TestResStatCheckDirFromEnv(t *testing.T) {
	for _, dir := range []string{"", "/recordings/.stats", "/elsewhere"} {
		t.Setenv(resStatEnvDir, dir)
		if err := resStatCheckDirFromEnv(); err != nil {
			t.Errorf("%q should be accepted: %v", dir, err)
		}
	}
	for _, dir := range []string{"stats", "./stats", "../stats"} {
		t.Setenv(resStatEnvDir, dir)
		if err := resStatCheckDirFromEnv(); err == nil || !strings.Contains(err.Error(), resStatEnvDir) {
			t.Errorf("%q should be refused with an error that names the variable: %v", dir, err)
		}
	}
}

func TestResStatSamplerFromEnv(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "stats")
	t.Setenv(resStatEnvInterval, "30s")
	t.Setenv(resStatEnvDir, dir)
	s, err := newResStatSamplerFromEnv(nil)
	if err != nil || s == nil {
		t.Fatalf("valid settings: %v", err)
	}
	if s.interval != 30*time.Second || s.dir != dir {
		t.Fatalf("interval %v, dir %q", s.interval, s.dir)
	}
	t.Setenv(resStatEnvInterval, "5s")
	if s, err := newResStatSamplerFromEnv(nil); err == nil || s != nil {
		t.Fatalf("an interval below 10s must refuse: %v, %v", s, err)
	}
	t.Setenv(resStatEnvInterval, "30s")
	t.Setenv(resStatEnvDir, "relative")
	if s, err := newResStatSamplerFromEnv(nil); err == nil || s != nil {
		t.Fatalf("a relative folder must refuse: %v, %v", s, err)
	}
}

func TestResStatRunnerWithBadSettingsReturnsAtOnce(t *testing.T) {
	t.Setenv(resStatEnvInterval, "5s")
	var logs []string
	run := resStatRunnerWith(func(format string, args ...any) { logs = append(logs, fmt.Sprintf(format, args...)) })
	run(context.Background())
	if len(logs) != 1 || !strings.Contains(logs[0], resStatEnvInterval) || !strings.Contains(logs[0], "not started") {
		t.Fatalf("want one line that says why: %v", logs)
	}
}

// resStatReadRepoFile reads a file by its path from the repository root. TestMain (testmain_test.go) changes the
// working directory to the repository root before any test runs, so these paths must not start with ../..
func resStatReadRepoFile(t *testing.T, rel string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.FromSlash(rel))
	if err != nil {
		t.Fatalf("%s: %v", rel, err)
	}
	return string(data)
}

func TestResStatComposeLinesAreCommentedOut(t *testing.T) {
	text := resStatReadRepoFile(t, "docs/compose/compose.yaml")
	seen := map[string]bool{}
	for _, line := range strings.Split(text, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "SIMPLENVR_STATS") {
			t.Errorf("statistics must be off in the example: %q", trimmed)
		}
		for _, name := range []string{resStatEnvEnable, resStatEnvDir, resStatEnvInterval} {
			if strings.HasPrefix(trimmed, "# "+name+":") {
				seen[name] = true
			}
		}
	}
	for _, name := range []string{resStatEnvEnable, resStatEnvDir, resStatEnvInterval} {
		if !seen[name] {
			t.Errorf("compose example is missing a commented-out %s line", name)
		}
	}
	if !strings.Contains(text, "\n      NVR_EXPORT_SCRATCH_DIR: /exports\n") {
		t.Error("the existing environment lines must be untouched")
	}
	if strings.Contains(text, "SIMPLENVR_STATS_RAW_DAYS") {
		t.Error("there is no raw-days setting")
	}
}

func TestResStatReadmeAndSpecNameTheVariables(t *testing.T) {
	readme := resStatReadRepoFile(t, "README.md")
	for _, name := range []string{resStatEnvEnable, resStatEnvDir, resStatEnvInterval, "history.csv", ".stats"} {
		if !strings.Contains(readme, name) {
			t.Errorf("README must mention %s", name)
		}
	}
	spec := resStatReadRepoFile(t, "docs/specs/instrumentation.md")
	if strings.Contains(spec, "SIMPLENVR_STATS_RAW_DAYS") {
		t.Error("the spec must not describe a raw-days setting that does not exist")
	}
	for _, name := range []string{resStatEnvEnable, resStatEnvDir, resStatEnvInterval} {
		if !strings.Contains(spec, name) {
			t.Errorf("the spec must mention %s", name)
		}
	}
}
