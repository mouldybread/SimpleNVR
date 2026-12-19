package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// Issue 53, checkpoint 1. Two operator settings for the continuous recorder, both read when a session starts.
//
// SIMPLENVR_SEGMENT_SECONDS sets the target file length (default 600). The range keeps a day folder well
// under the 8,192 entry scan bound: 86400 / 15 = 5,760 files per camera per day at the shortest value.
//
// SIMPLENVR_RECORDING_FORMAT chooses how the muxer writes a file:
//   faststart (default): the file is not readable until it is closed; the muxer then rewrites it with the
//                        index at the front. A killed FFmpeg loses the open file.
//   hybrid:              the file is written as a fragmented MP4 (readable while it grows and after a crash)
//                        and FFmpeg converts it to a regular MP4 when it closes. FFmpeg documents
//                        hybrid_fragmented as incompatible with faststart, so finished files keep the index at
//                        the end. It needs FFmpeg 7.1 or newer; an older FFmpeg falls back to faststart.
//
// A wrong value never stops recording. It is ignored with one log line and the default is used.

const (
	segmentSecondsEnv        = "SIMPLENVR_SEGMENT_SECONDS"
	recordingFormatEnv       = "SIMPLENVR_RECORDING_FORMAT"
	defaultSegmentSeconds    = 600
	minSegmentSeconds        = 15
	maxSegmentSeconds        = 3600
	recordingFormatFaststart = "faststart"
	recordingFormatHybrid    = "hybrid"
	hybridMovflags           = "+frag_keyframe+empty_moov+default_base_moof+hybrid_fragmented"
)

var (
	errSegmentSeconds  = fmt.Errorf("must be a whole number of seconds from %d to %d", minSegmentSeconds, maxSegmentSeconds)
	errRecordingFormat = errors.New("must be faststart or hybrid")
)

func parseSegmentSeconds(raw string) (int, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return defaultSegmentSeconds, nil
	}
	value := 0
	for _, r := range raw {
		if r < '0' || r > '9' || value > maxSegmentSeconds {
			return defaultSegmentSeconds, errSegmentSeconds
		}
		value = value*10 + int(r-'0')
	}
	if value < minSegmentSeconds || value > maxSegmentSeconds {
		return defaultSegmentSeconds, errSegmentSeconds
	}
	return value, nil
}

func parseRecordingFormat(raw string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", recordingFormatFaststart:
		return recordingFormatFaststart, nil
	case recordingFormatHybrid:
		return recordingFormatHybrid, nil
	}
	return recordingFormatFaststart, errRecordingFormat
}

var recordingConfigWarnings sync.Map

func warnRecordingConfigOnce(message string) {
	if _, seen := recordingConfigWarnings.LoadOrStore(message, true); !seen {
		log.Print(message)
	}
}

// configuredSegmentSeconds is the file length the recorder asks FFmpeg for.
func configuredSegmentSeconds() int {
	seconds, err := parseSegmentSeconds(os.Getenv(segmentSecondsEnv))
	if err != nil {
		warnRecordingConfigOnce(fmt.Sprintf("%s ignored (%v); using %d", segmentSecondsEnv, err, defaultSegmentSeconds))
	}
	return seconds
}

// continuousSegmentFormatOptions is the value of -segment_format_options for the session.
func continuousSegmentFormatOptions() string {
	format, err := parseRecordingFormat(os.Getenv(recordingFormatEnv))
	if err != nil {
		warnRecordingConfigOnce(fmt.Sprintf("%s ignored (%v); using %s", recordingFormatEnv, err, recordingFormatFaststart))
	}
	if format == recordingFormatHybrid {
		if hybridFragmentedSupported() {
			return "movflags=" + hybridMovflags
		}
		warnRecordingConfigOnce(fmt.Sprintf("%s=hybrid needs an FFmpeg with the hybrid_fragmented flag (7.1 or newer); using %s", recordingFormatEnv, recordingFormatFaststart))
	}
	return "movflags=+faststart"
}

var hybridProbe struct {
	once sync.Once
	ok   bool
}

func cachedHybridProbe() bool {
	hybridProbe.once.Do(func() { hybridProbe.ok = probeHybridFragmented() })
	return hybridProbe.ok
}

// hybridFragmentedSupported is a variable so tests can replace it.
var hybridFragmentedSupported = cachedHybridProbe

// probeHybridFragmented asks the installed FFmpeg whether its mp4 muxer knows the flag.
func probeHybridFragmented() bool {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "ffmpeg", "-hide_banner", "-h", "muxer=mp4").CombinedOutput()
	return err == nil && strings.Contains(string(out), "hybrid_fragmented")
}
