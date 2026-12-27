package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os/exec"
	"path/filepath"
	"strconv"
	"time"
)

// An event's working files are deleted once they hold nothing the published clip
// lacks. FFmpeg can finish without an error although it skipped a damaged input,
// so its exit status is not enough: the clip must contain every video frame of
// every input. In every other case the files stay in temp/.

var errEventClipIncomplete = errors.New("the clip does not contain everything in the working files")

const eventClipCountBudget = 30 * time.Second

type mediaFrameCount struct{ video, audio int }

// countMediaFrames reads the counts from the MP4 index and decodes nothing.
func countMediaFrames(parent context.Context, path string) (mediaFrameCount, error) {
	ctx, cancel := context.WithTimeout(parent, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "ffprobe", "-v", "error", "-show_entries", "stream=codec_type,nb_frames", "-of", "json", path)
	cmd.WaitDelay = 2 * time.Second
	data, err := cmd.Output()
	if err != nil {
		return mediaFrameCount{}, err
	}
	return decodeMediaFrameCount(data)
}

func decodeMediaFrameCount(data []byte) (mediaFrameCount, error) {
	var raw struct {
		Streams []struct {
			Type   string `json:"codec_type"`
			Frames string `json:"nb_frames"`
		} `json:"streams"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return mediaFrameCount{}, err
	}
	var out mediaFrameCount
	seen := map[string]bool{}
	for _, s := range raw.Streams {
		if s.Type != "video" && s.Type != "audio" {
			continue
		}
		n, err := strconv.Atoi(s.Frames)
		if err != nil || n < 0 || seen[s.Type] {
			return mediaFrameCount{}, fmt.Errorf("unusable %s frame count", s.Type)
		}
		seen[s.Type] = true
		if s.Type == "video" {
			out.video = n
		} else {
			out.audio = n
		}
	}
	return out, nil
}

// checkEventClipComplete compares the assembled file with its inputs. It runs
// before publication, so no other recording waits for it.
func checkEventClipComplete(parent context.Context, job *bufferEvent, eventFile, clip string) error {
	ctx, cancel := context.WithTimeout(parent, eventClipCountBudget)
	defer cancel()
	got, err := countMediaFrames(ctx, clip)
	if err != nil {
		return err
	}
	capture, err := countMediaFrames(ctx, eventFile)
	if err != nil {
		return err
	}
	if capture.video == 0 {
		return errEventNoVideo
	}
	want := capture.video
	audio := 0
	for i, file := range job.preFiles {
		n, err := countMediaFrames(ctx, file)
		if err != nil {
			return fmt.Errorf("%s: %w", filepath.Base(file), err)
		}
		if job.join != nil && job.join.cut && i == job.join.input {
			// The rest of this input is in the capture.
			want += job.join.frames
			continue
		}
		want += n.video
		audio += n.audio
	}
	// The join trims sound on both sides, so only whole inputs are counted.
	if got.video != want || got.audio < audio || (capture.audio > 0 && got.audio == 0) {
		return fmt.Errorf("%w: %d of %d video frames, %d audio packets, at least %d expected", errEventClipIncomplete, got.video, want, got.audio, audio)
	}
	return nil
}

// releaseEventStaging deletes the working files of a published event. It runs on
// the job's worker with the publication's lease still held. The published clip is
// checked again before every deletion.
func (bm *BufferManager) releaseEventStaging(borrowed *eventRecoveryBorrow, job *bufferEvent) bool {
	if borrowed == nil || !borrowed.terminal || borrowed.output == nil || job.inventory == nil || job.recoveryFailed {
		return false
	}
	m := job.recovery
	if m == nil || m.State != "published" || m.Partial || m.FailureCode != "" || m.OutputPublished != filepath.Base(borrowed.output.path) {
		return false
	}
	guard := func() error { return borrowed.output.check(borrowed.ctx, borrowed.lease) }
	result, err := releaseOwnedStagingLeased(borrowed.ctx, borrowed.lease, job.inventory, guard)
	if err != nil {
		log.Printf("Unable to delete all working files for camera %s event %s: %v", bm.camera.ID, job.event.ID, err)
	}
	return result.DirectoryRemoved
}
