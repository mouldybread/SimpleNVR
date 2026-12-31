package main

import (
	"context"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// An event whose recording was interrupted still has footage: the time before the
// trigger, often the capture up to the interruption, and the prebuffer segments
// that closed since. It is published as a partial clip, and the working files are
// kept. Interruptions are a camera that drops, a recorder that stops, and a server
// that ended without stopping its recorders.

// publishInterruptedEvent runs on the job's worker instead of the normal assembly.
// It lasts at most recordingFinalizeGrace once the recorder is stopping. What it
// cannot finish by then is published after the next start.
func (bm *BufferManager) publishInterruptedEvent(job *bufferEvent) string {
	// A trigger from now on needs its own capture, not a follow-on of this one.
	bm.closeOpen(job, false)
	defer bm.releaseBridge(job)
	if job.recovery == nil || job.recoveryFailed {
		return ""
	}
	ctx, cancel := publicationContext(bm.ctx)
	defer cancel()
	capture := filepath.Join(job.dir, "event.mp4")
	usable := validateRecording(ctx, capture) == nil
	switch {
	case job.join != nil: // stopped after the clip's footage was complete
		if !job.join.noCapture && !usable {
			return ""
		}
		return bm.assembleEventRecording(ctx, job, capture, job.inventory == nil)
	case job.inventory == nil || job.timing == nil: // found after a restart: no segments are left to add
	case usable:
		if err := bm.tryBridgeEventGap(ctx, job, capture); err != nil {
			log.Printf("Interrupted event clip for camera %s event %s is assembled without the footage around the trigger: %v", bm.camera.ID, job.event.ID, err)
		}
	default:
		if bm.useEventSegments(ctx, job) == nil {
			// The segmenter recorded the whole event, so nothing is missing.
			return bm.assembleEventRecording(ctx, job, capture, false)
		}
	}
	if !usable {
		// Do not replace a capture failure checkpoint if even the first
		// selected input is unreadable. The output, not this check, sets length.
		if len(job.preFiles) == 0 || validateRecording(ctx, job.preFiles[0]) != nil {
			return ""
		}
		job.join = &eventJoin{noCapture: true}
	}
	return bm.assembleEventRecording(ctx, job, capture, true)
}

// recordingFileDuration returns 0 for a file that cannot be read.
func recordingFileDuration(parent context.Context, path string) time.Duration {
	ctx, cancel := context.WithTimeout(parent, bridgeProbeBudget)
	defer cancel()
	file, err := os.Open(path)
	if err != nil {
		return 0
	}
	defer file.Close()
	duration, err := probeVideoDuration(ctx, file)
	if err != nil {
		return 0
	}
	return duration
}

// recoverInterruptedEvent publishes a set that an earlier run of the server left
// without a clip. It returns false without an error if there is nothing to publish.
func recoverInterruptedEvent(ctx context.Context, n *NVR, c eventLeftovers, set string) (bool, error) {
	dir := filepath.Join(c.dir, "temp", set)
	root, err := os.Open(dir)
	if err != nil {
		return false, err
	}
	data, missing, err := readRecoverySnapshot(ctx, root)
	root.Close()
	if err != nil || missing {
		return false, err
	}
	m, err := parseRecoveryManifest(data, c.id)
	if err != nil || m.State == "published" {
		return false, err
	}
	job := &bufferEvent{event: Event{ID: m.EventID, Label: "event"}, dir: dir, preStart: m.CreatedAt, keepStaging: true, recovery: m}
	n.mu.RLock()
	current := n.cameras[c.id] == c.camera && c.camera.RecordDir == c.dir
	for _, event := range n.events {
		if event.ID == m.EventID {
			job.event.Label = event.Label
		}
	}
	n.mu.RUnlock()
	if !current {
		return false, errLeftoverUnclear
	}
	job.event.StartTime, job.event.Duration, job.event.CreatedAt = m.RequestedStart, m.DurationSeconds, m.CreatedAt
	if len(m.Inputs) > 0 {
		job.preStart = m.Inputs[0].Start
	}
	// The server can have ended after publishing the clip but before noting it, and
	// startup recovery can have adopted the assembled file.
	if exists, err := eventClipExists(c.dir, m.EventID, job.preStart); err != nil || exists {
		return false, err
	}
	if err := checkRecordingStorage(c.dir); err != nil {
		return false, err
	}
	// A power loss can leave the newest files missing or damaged.
	for _, input := range m.Inputs {
		path := filepath.Join(dir, input.Name)
		if validateRecording(ctx, path) != nil {
			break
		}
		job.preFiles = append(job.preFiles, path)
	}
	if err := job.restoreJoin(ctx); err != nil {
		return false, err
	}
	m.Inputs = m.Inputs[:len(job.preFiles)]
	if len(m.Inputs) == 0 {
		job.preStart = m.CreatedAt
		if exists, err := eventClipExists(c.dir, m.EventID, m.CreatedAt); err != nil || exists {
			return false, err
		}
	}
	bm := newBufferManager(ctx, &Camera{ID: c.id, RecordDir: c.dir})
	defer bm.cancel()
	bm.slots <- struct{}{}
	defer bm.releaseJob(job)
	return bm.publishInterruptedEvent(job) != "", nil
}

// eventClipExists looks for a clip with this event's ID in its name.
func eventClipExists(camera, eventID string, start time.Time) (bool, error) {
	id := "_" + sanitizeFilename(eventID)
	for _, dir := range []string{camera, filepath.Join(camera, stampedDayName(start))} {
		entries, err := os.ReadDir(dir)
		if err != nil && !os.IsNotExist(err) {
			return false, err
		}
		for _, entry := range entries {
			if name := strings.TrimSuffix(entry.Name(), ".tmp"); strings.HasSuffix(name, id+".mp4") || strings.HasSuffix(name, id+"_partial.mp4") {
				return true, nil
			}
		}
	}
	return false, nil
}
