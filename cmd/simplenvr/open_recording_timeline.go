package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"time"
)

// Issue 53, checkpoint 3. The opt-in timeline entry for a recording that is still being written.
//
// The entry comes from the registry alone. It does not read the folder or the file, so whether it exists
// cannot depend on whether a fragment is complete yet, and the validator can cover it with one number per
// camera. The page asks /api/recordings/open/state for what can be played.

// openRecordingETag folds each camera's registry generation into a timeline validator. The generation changes
// when a session starts or ends and when the open file changes, and stays the same while the open file grows,
// so a poll still gets 304 while the page draws the open block up to the current time itself. The cameras are
// in the order the validator used.
func openRecordingETag(etag string, cameras []timelineCamera) string {
	h := sha256.New()
	h.Write([]byte(etag))
	for _, cam := range cameras {
		state, known := openRecordings.current(cam.ID)
		fmt.Fprintf(h, "\nopen|%s|%d|%t|%t", cam.ID, state.Generation, known && state.Running, known && state.Hybrid)
	}
	sum := h.Sum(nil)
	return "\"" + hex.EncodeToString(sum[:16]) + "\""
}

// openRecordingSegments returns one entry for each camera whose continuous session is running and writes the
// hybrid format, if the open file overlaps the window. The entry ends now.
func openRecordingSegments(cameras []timelineCamera, window timelineWindow, now time.Time) []TimelineSegment {
	var out []TimelineSegment
	for _, cam := range cameras {
		state, known := openRecordings.current(cam.ID)
		if !known || !state.Running || !state.Hybrid || state.ID == "" || state.OpenedAt.IsZero() {
			continue
		}
		start, end := state.OpenedAt.UTC(), now.UTC()
		if !start.Before(window.End) || !end.After(window.Start) {
			continue
		}
		out = append(out, TimelineSegment{CameraID: cam.ID, CameraName: cam.Name, StartTime: start, EndTime: end, InProgress: true, OpenID: state.ID, OpenGeneration: state.Generation})
	}
	return out
}
