package main

import (
	"context"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Issue 54, batch B4c. One long-lived FFmpeg per camera replaces the old one-FFmpeg-per-chunk recorder.
// The segment muxer cuts a file every durationSeconds (at the next keyframe, so a file can run up to one
// keyframe interval longer). Closed files arrive as CSV rows on stdout and are published by a worker, so a
// slow disk never blocks the pipe. runContinuousRecorder still owns retries: this function returns only when
// FFmpeg is gone, and it always returns an error unless the parent context was cancelled.

// continuousStallGrace is how long past the segment time FFmpeg may go without closing a file before it is
// treated as hung. A variable so tests can shorten it.
var continuousStallGrace = 60 * time.Second

const continuousPublishQueue = 8

func continuousHealthWorkerFor(cam *Camera) *continuousHealthWorker {
	continuousHealth.Lock()
	defer continuousHealth.Unlock()
	return continuousHealth.workers[cam]
}

func recordContinuousSession(ctx context.Context, cam *Camera, durationSeconds int) error {
	label := sanitizeFilename(cam.Name) + "_" + generateID("segment", time.Now().UTC())
	sessionCtx, cancelSession := context.WithCancel(ctx)
	defer cancelSession()
	// Read once, so the session knows whether its files can be read while they grow (issue 53, checkpoint 3).
	formatOptions := continuousSegmentFormatOptions()
	// The explicit -map is required. With the segment muxer and an output named *.mp4.tmp, FFmpeg cannot
	// choose streams from the file name and fails with "Output file does not contain any stream" (exit 234).
	// Video is mapped, audio only when the camera has it.
	cmd := ffmpegCommand(sessionCtx, "-hide_banner", "-loglevel", "error", "-nostats", "-rtsp_transport", "tcp", "-timeout", rtspIdleTimeout,
		"-fflags", "+genpts+igndts+ignidx+discardcorrupt", "-i", cam.RTSPUrl,
		"-map", "0:v:0", "-map", "0:a:0?", "-c", "copy",
		"-f", "segment", "-segment_time", strconv.Itoa(durationSeconds), "-segment_format", "mp4",
		"-segment_format_options", formatOptions, "-reset_timestamps", "1", "-strftime", "1",
		"-segment_list", "pipe:1", "-segment_list_type", "csv", "-segment_list_size", "0",
		continuousSegmentPattern(label))
	cmd.Dir = cam.RecordDir
	cmd.Env = append(os.Environ(), "TZ=UTC")
	stderr := &recordingStderrTail{}
	cmd.Stderr = stderr
	stdout, err := cmd.StdoutPipe()
	if err == nil {
		if err = cmd.Start(); err != nil {
			stdout.Close()
		}
	}
	if err != nil {
		return continuousAttemptOutcome(ctx.Err(), nil, err, nil, "", nil)
	}
	sessionStart := time.Now()
	openRecordings.begin(cam.ID, label, strings.Contains(formatOptions, "hybrid_fragmented"))
	defer openRecordings.end(cam.ID, label)

	// Watchdog: every closed file proves FFmpeg is alive. Silence for longer than a segment plus the grace
	// means a hung process, which is interrupted (and killed after ffmpegStopGrace) so the retry loop restarts it.
	var stalled atomic.Bool
	limit := time.Duration(durationSeconds)*time.Second + continuousStallGrace
	watchdog := time.AfterFunc(limit, func() {
		stalled.Store(true)
		cancelSession()
	})
	defer watchdog.Stop()

	worker := continuousHealthWorkerFor(cam)
	var mu sync.Mutex
	var lastPublishErr error
	publishCtx, sessionOver := context.WithCancel(ctx)
	defer sessionOver()
	publisher := newContinuousSegmentPublisher(continuousPublishQueue,
		func(segment continuousSegment) error { return publishContinuousSegment(publishCtx, cam.RecordDir, segment) },
		func(segment continuousSegment, err error) {
			mu.Lock()
			lastPublishErr = err
			mu.Unlock()
			if worker == nil {
				return
			}
			if err != nil {
				updateContinuousHealth(cam, worker, continuousAttemptOutcome(nil, nil, nil, err, segment.Path, nil))
			} else {
				updateContinuousHealth(cam, worker, nil)
			}
		})

	segments := 0
	var previousClose time.Time
	skipped, readErr := readContinuousSegmentList(stdout, cam.RecordDir, label, func(segment continuousSegment) {
		segments++
		watchdog.Reset(limit)
		// The muxer closed this file, so the open file is now a different one.
		openRecordings.rotate(cam.ID, label, filepath.Base(segment.Path))
		// Stamp from when the muxer closed the file, not from the file name (see continuous_segments.go).
		closed := time.Now()
		opened := previousClose
		if opened.IsZero() {
			opened = firstSegmentOpened(sessionStart, closed, segment.Start)
		}
		segment = segment.anchoredAt(closed, previousClose).notAfterOpen(opened)
		previousClose = closed
		// A file closed because the session is being interrupted is shorter than requested.
		segment.Partial = ctx.Err() != nil || stalled.Load()
		if !publisher.submit(segment) {
			log.Printf("Recording publication is behind for camera %s; segment will be published later", cam.ID)
		}
	})
	if readErr != nil {
		// FFmpeg would block on a pipe nobody reads.
		cancelSession()
	}
	runErr := cmd.Wait()

	// Freeze the capture outcome as FFmpeg returns. Publication runs under its own deadline and must not
	// rewrite it.
	var captureErr error
	if stalled.Load() && ctx.Err() == nil {
		captureErr = context.DeadlineExceeded
	}
	// From here the camera is not being recorded, so files no longer wait long for the media lease.
	sessionOver()
	publisher.close()

	// An FFmpeg that died with a file open leaves a temporary file of this session. Publish what is valid as
	// a partial recording; anything else stays for inspection, as startup recovery would leave it.
	leftovers, _ := filepath.Glob(filepath.Join(cam.RecordDir, "*_"+label+".mp4.tmp"))
	for _, path := range leftovers {
		fileCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), recordingFinalizeGrace)
		_, err := recoverStampedTemporary(fileCtx, cam.RecordDir, path, validateRecording)
		cancel()
		if err != nil {
			removeEmptyRecording(path)
			mu.Lock()
			lastPublishErr = err
			mu.Unlock()
		}
	}
	if skipped > 0 {
		log.Printf("Segment list for camera %s had %d unusable rows", cam.ID, skipped)
	}

	mu.Lock()
	publishErr := lastPublishErr
	mu.Unlock()
	err = continuousAttemptOutcome(ctx.Err(),captureErr,runErr,publishErr,"",stderr.data)
	if err == nil {
		notice := continuousRecordingNotice{Code: "recording_stream_ended", Message: "Recording stream ended. Check the camera or stream server."}
		if segments == 0 {
			notice = continuousRecordingNotice{Code: "recording_output_missing", Message: "Recorder finished without creating its output file."}
		}
		err = &continuousRecordingError{notice: notice}
	}
	return err
}
