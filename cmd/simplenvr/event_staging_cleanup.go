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
	"strings"
	"time"
)

// An event's working files are deleted once they hold nothing the published clip
// lacks. FFmpeg can finish without an error although it skipped a damaged input,
// so its exit status is not enough: the clip must contain every video frame of
// every input, in order. In every other case the files stay in temp/.

var errEventClipIncomplete = errors.New("the clip does not contain everything in the working files")

// Long events are read once more from disk, so this is generous. Running out of it
// only keeps the files.
const eventClipCheckBudget = 2 * time.Minute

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
// without the media lease, so no other recording waits for it.
func checkEventClipComplete(parent context.Context, preFiles []string, join *eventJoin, eventFile, clip string) error {
	ctx, cancel := context.WithTimeout(parent, eventClipCheckBudget)
	defer cancel()
	got, err := countMediaFrames(ctx, clip)
	if err != nil {
		return err
	}
	capture, err := countMediaFrames(ctx, eventFile)
	if err != nil {
		return err
	}
	noCapture := join != nil && join.noCapture
	if (capture.video == 0) != noCapture {
		return errEventNoVideo
	}
	type part struct {
		file   string
		frames int
	}
	var parts []part
	want, audio := capture.video, 0
	for i, file := range preFiles {
		n, err := countMediaFrames(ctx, file)
		if err != nil {
			return fmt.Errorf("%s: %w", filepath.Base(file), err)
		}
		if join != nil && join.cut && i == join.input {
			// The rest of this input is in the capture.
			want += join.frames
			parts = append(parts, part{file, join.frames})
			continue
		}
		want += n.video
		parts = append(parts, part{file, n.video})
		audio += n.audio
	}
	// The join can trim sound on both sides, so only inputs used whole are counted.
	if join == nil || !join.trim && !noCapture {
		audio += capture.audio
	}
	if got.video != want || got.audio < audio || (capture.audio > 0 && got.audio == 0) {
		return fmt.Errorf("%w: %d of %d video frames, %d audio packets, at least %d expected", errEventClipIncomplete, got.video, want, got.audio, audio)
	}
	// The same number of frames could still be the wrong ones.
	clipFrames, err := listVideoFrames(ctx, clip)
	if err != nil {
		return err
	}
	if !noCapture {
		parts = append(parts, part{eventFile, capture.video})
	}
	for _, p := range parts {
		frames, err := listVideoFrames(ctx, p.file)
		if err != nil {
			return fmt.Errorf("%s: %w", filepath.Base(p.file), err)
		}
		if len(frames) < p.frames || len(clipFrames) < p.frames || !sameVideoFrames(clipFrames[:p.frames], frames[:p.frames]) {
			return fmt.Errorf("%w: the video of %s differs", errEventClipIncomplete, filepath.Base(p.file))
		}
		clipFrames = clipFrames[p.frames:]
	}
	if len(clipFrames) != 0 {
		return fmt.Errorf("%w: %d extra video frames", errEventClipIncomplete, len(clipFrames))
	}
	return nil
}

type videoFrame struct {
	size int
	key  bool
}

// listVideoFrames returns the stored size of every frame. Compressed sizes vary
// from frame to frame, so a sequence of them identifies the footage without
// decoding it.
func listVideoFrames(ctx context.Context, path string) ([]videoFrame, error) {
	cmd := exec.CommandContext(ctx, "ffprobe", "-v", "error", "-select_streams", "v:0", "-show_entries", "packet=size,flags", "-of", "csv=p=0", path)
	cmd.WaitDelay = 2 * time.Second
	data, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	var frames []videoFrame
	for _, line := range strings.Fields(string(data)) {
		size, flags, ok := strings.Cut(line, ",")
		n, err := strconv.Atoi(size)
		if !ok || err != nil || n <= 0 {
			return nil, errors.New("unusable video frame list")
		}
		frames = append(frames, videoFrame{n, strings.HasPrefix(flags, "K")})
	}
	return frames, nil
}

// Joining can add the stream's parameter sets to a keyframe, never remove data.
func sameVideoFrames(clip, input []videoFrame) bool {
	for i, want := range input {
		got := clip[i]
		if got.key != want.key || got.size < want.size || (!want.key && got.size != want.size) {
			return false
		}
	}
	return len(clip) == len(input)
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
