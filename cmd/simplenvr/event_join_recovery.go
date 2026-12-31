package main

import (
	"context"
	"io"
	"math"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

func (m *eventRecoveryManifest) inputNames() []string {
	names := make([]string, len(m.Inputs))
	for i, input := range m.Inputs {
		names[i] = input.Name
	}
	return names
}

func (m *eventRecoveryManifest) parseJoin(plan string) (*eventJoin, error) {
	if plan == "" || len(plan) > maxEventConcatPlanBytes {
		return nil, errRecoveryInspection
	}
	j, err := parseEventConcatPlan(plan, m.inputNames(), m.CaptureName)
	if err != nil || j == nil {
		return j, err
	}
	last := len(m.Inputs) - 1
	if last < 0 || j.input != -1 && !j.noCapture && j.input != last || j.cut && j.duration <= 0 {
		return nil, errRecoveryInspection
	}
	for _, v := range []float64{j.duration, j.outpoint, j.inpoint} {
		if math.IsNaN(v) || v < 0 || v > maxStampedSpan.Seconds() {
			return nil, errRecoveryInspection
		}
	}
	return j, nil
}

// Only reuse a regular local list byte-identical to the validated plan.
func readEventPlan(path string) (string, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return "", err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxEventConcatPlanBytes {
		return "", errRecoveryInspection
	}
	data, err := io.ReadAll(io.LimitReader(f, maxEventConcatPlanBytes+1))
	if err != nil || len(data) == 0 || int64(len(data)) != info.Size() {
		return "", errRecoveryInspection
	}
	return string(data), nil
}

func (job *bufferEvent) restoreJoin(ctx context.Context) error {
	m := job.recovery
	plan := m.JoinPlan
	legacy, err := readEventPlan(filepath.Join(job.dir, "concat.txt"))
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if plan == "" {
		plan = legacy
	}
	if plan == "" {
		return nil
	}
	j, err := m.parseJoin(plan)
	if err != nil {
		return err
	}
	if legacy != "" && legacy != plan {
		// A previous recovery may have fallen back to segments after a missing capture.
		if old, err := m.parseJoin(legacy); err != nil || old != nil || j == nil || !j.noCapture {
			return errRecoveryInspection
		}
	}
	if j == nil {
		return nil
	}
	if len(job.preFiles) != len(m.Inputs) {
		return errRecoveryInspection
	}
	if j.noCapture {
		job.join = j
		return nil
	}
	// Recompute the exact directives from the matched packet, not the stored numbers.
	last := len(job.preFiles) - 1
	media, err := probeBridgeMedia(ctx, job.preFiles[last], 0)
	if err != nil {
		return err
	}
	capture, err := probeBridgeMedia(ctx, filepath.Join(job.dir, m.CaptureName), bridgeMatchFrames)
	if err != nil || len(capture.packets) == 0 {
		return errRecoveryInspection
	}
	packet := 0
	if j.cut {
		_, p, ok := matchBridge([]bridgeMedia{media}, capture)
		if !ok || p == 0 {
			return errRecoveryInspection
		}
		packet = p
	}
	actual := newEventJoin(last, media, packet, capture)
	expected, err := eventConcatPlan(m.inputNames(), m.CaptureName, actual)
	if err != nil || expected != plan {
		return errRecoveryInspection
	}
	job.join = actual
	return nil
}
