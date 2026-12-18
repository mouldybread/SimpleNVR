package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Statistics settings from the environment (docs/specs/instrumentation.md, ST4). A bad value stops the sampler
// from starting and says why in the log. It never stops the application: recording does not depend on this.

const (
	resStatEnvInterval = "SIMPLENVR_STATS_INTERVAL"
	resStatMinInterval = 10 * time.Second
	resStatMaxInterval = 10 * time.Minute
)

// resStatIntervalFromEnv reads SIMPLENVR_STATS_INTERVAL. Unset or blank is the default of 60 seconds. Anything
// else must be a duration with a unit, such as 30s or 2m, from 10 seconds to 10 minutes.
func resStatIntervalFromEnv() (time.Duration, error) {
	raw := strings.TrimSpace(os.Getenv(resStatEnvInterval))
	if raw == "" {
		return resStatInterval, nil
	}
	interval, err := time.ParseDuration(raw)
	if err != nil {
		return 0, fmt.Errorf("%s=%q is not a duration such as 60s or 2m", resStatEnvInterval, raw)
	}
	if interval < resStatMinInterval || interval > resStatMaxInterval {
		return 0, fmt.Errorf("%s=%q is outside the allowed range of %s to %s", resStatEnvInterval, raw, resStatMinInterval, resStatMaxInterval)
	}
	return interval, nil
}

// resStatCheckDirFromEnv requires SIMPLENVR_STATS_DIR, when set, to be an absolute path, so the files cannot end
// up relative to whatever folder the application happens to run in.
func resStatCheckDirFromEnv() error {
	dir := os.Getenv(resStatEnvDir)
	if dir == "" || filepath.IsAbs(dir) {
		return nil
	}
	return fmt.Errorf("%s=%q must be an absolute path", resStatEnvDir, dir)
}

// newResStatSamplerFromEnv builds the application's sampler from the environment, or says what is wrong with it.
func newResStatSamplerFromEnv(logf func(format string, args ...any)) (*resStatSampler, error) {
	interval, err := resStatIntervalFromEnv()
	if err != nil {
		return nil, err
	}
	if err := resStatCheckDirFromEnv(); err != nil {
		return nil, err
	}
	s := newResStatSampler()
	s.interval = interval
	if logf != nil {
		s.logf = logf
	}
	return s, nil
}

// resStatRunner is the background job main.go starts when SIMPLENVR_STATS=1. With a bad setting it logs why and
// returns at once, so the application carries on without statistics.
func resStatRunner() func(context.Context) {
	return resStatRunnerWith(log.Printf)
}

func resStatRunnerWith(logf func(format string, args ...any)) func(context.Context) {
	s, err := newResStatSamplerFromEnv(logf)
	if err != nil {
		return func(context.Context) { logf("Statistics not started: %v", err) }
	}
	return s.Run
}
