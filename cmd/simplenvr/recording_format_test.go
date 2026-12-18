package main

import (
	"context"
	"encoding/binary"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// Issue 53, checkpoint 1. The tests that need FFmpeg 7.1 or newer (hybrid_fragmented) skip on an older FFmpeg
// unless SIMPLENVR_REQUIRE_HYBRID=1, which the Docker test script sets.

func TestParseSegmentSeconds(t *testing.T) {
	for _, tc := range []struct {
		raw  string
		want int
		bad  bool
	}{
		{"", 600, false}, {"600", 600, false}, {" 120 ", 120, false}, {"15", 15, false}, {"3600", 3600, false},
		{"14", 600, true}, {"3601", 600, true}, {"0", 600, true}, {"-5", 600, true}, {"abc", 600, true},
		{"60.5", 600, true}, {"99999999999999999999", 600, true},
	} {
		got, err := parseSegmentSeconds(tc.raw)
		if got != tc.want || (err != nil) != tc.bad {
			t.Errorf("%q: got %d, %v", tc.raw, got, err)
		}
	}
}

func TestParseRecordingFormat(t *testing.T) {
	for _, tc := range []struct {
		raw  string
		want string
		bad  bool
	}{
		{"", "faststart", false}, {"faststart", "faststart", false}, {"Hybrid", "hybrid", false},
		{" hybrid ", "hybrid", false}, {"hybird", "faststart", true}, {"fragmented", "faststart", true},
	} {
		got, err := parseRecordingFormat(tc.raw)
		if got != tc.want || (err != nil) != tc.bad {
			t.Errorf("%q: got %q, %v", tc.raw, got, err)
		}
	}
}

func TestConfiguredSegmentSecondsReadsEnvironment(t *testing.T) {
	t.Setenv(segmentSecondsEnv, "")
	if got := configuredSegmentSeconds(); got != 600 {
		t.Fatalf("default %d", got)
	}
	t.Setenv(segmentSecondsEnv, "120")
	if got := configuredSegmentSeconds(); got != 120 {
		t.Fatalf("set %d", got)
	}
	t.Setenv(segmentSecondsEnv, "1")
	if got := configuredSegmentSeconds(); got != 600 {
		t.Fatalf("out of range must fall back, got %d", got)
	}
}

func TestContinuousSessionCommandLineFormat(t *testing.T) {
	old := hybridFragmentedSupported
	defer func() { hybridFragmentedSupported = old }()
	for _, tc := range []struct {
		name      string
		env       string
		supported bool
		want      string
	}{
		{"default", "", true, "movflags=+faststart"},
		{"explicit faststart", "faststart", true, "movflags=+faststart"},
		{"hybrid", "hybrid", true, "movflags=" + hybridMovflags},
		{"hybrid on an FFmpeg without the flag", "hybrid", false, "movflags=+faststart"},
		{"typo", "hybird", true, "movflags=+faststart"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(recordingFormatEnv, tc.env)
			hybridFragmentedSupported = func() bool { return tc.supported }
			argsFile := filepath.Join(t.TempDir(), "args.txt")
			t.Setenv("SESSION_ARGS_FILE", argsFile)
			fakeContinuousTools(t, "printf '%s\\n' \"$@\" > \"$SESSION_ARGS_FILE\"\nexit 8\n")
			cam := &Camera{ID: "format-args", Name: "Front", RecordDir: t.TempDir(), RTSPUrl: "rtsp://fixture/stream"}
			_ = recordContinuousSession(context.Background(), cam, 600)
			raw, err := os.ReadFile(argsFile)
			if err != nil {
				t.Fatal(err)
			}
			args := strings.Split(strings.TrimSpace(string(raw)), "\n")
			got := ""
			for i, arg := range args {
				if arg == "-segment_format_options" && i+1 < len(args) {
					got = args[i+1]
				}
			}
			if got != tc.want {
				t.Fatalf("-segment_format_options = %q, want %q", got, tc.want)
			}
		})
	}
}

// topLevelBoxes lists the top-level MP4 boxes of a file. A file that is still being written can end in a
// partial box; the boxes before it are still returned, with an error.
func topLevelBoxes(path string) ([]string, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	total := info.Size()
	var boxes []string
	header := make([]byte, 16)
	for offset := int64(0); offset < total; {
		if total-offset < 8 {
			return boxes, fmt.Errorf("%d trailing bytes at offset %d", total-offset, offset)
		}
		if _, err := file.ReadAt(header[:8], offset); err != nil {
			return boxes, err
		}
		length := int64(binary.BigEndian.Uint32(header[:4]))
		kind := string(header[4:8])
		switch length {
		case 0:
			length = total - offset
		case 1:
			if total-offset < 16 {
				return boxes, fmt.Errorf("short large box at offset %d", offset)
			}
			if _, err := file.ReadAt(header[8:16], offset+8); err != nil {
				return boxes, err
			}
			length = int64(binary.BigEndian.Uint64(header[8:16]))
		}
		if length < 8 || offset+length > total {
			return append(boxes, kind), fmt.Errorf("box %q at offset %d claims %d bytes, %d remain", kind, offset, length, total-offset)
		}
		boxes = append(boxes, kind)
		offset += length
	}
	return boxes, nil
}

// moofCount is the number of top-level fragment boxes written so far, including one cut short by a kill.
func moofCount(path string) int {
	boxes, _ := topLevelBoxes(path)
	count := 0
	for _, kind := range boxes {
		if kind == "moof" {
			count++
		}
	}
	return count
}

// videoPacketCount is how many video packets FFprobe can read from the file as it stands.
func videoPacketCount(path string) (int, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "ffprobe", "-v", "error", "-f", "mp4", "-count_packets", "-select_streams", "v:0",
		"-show_entries", "stream=nb_read_packets", "-of", "csv=p=0", path).Output()
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(strings.Trim(string(out), ", \r\n\t"))
}

// decodeFile runs FFmpeg over the file as an MP4. frames 0 means the whole file.
func decodeFile(path string, frames int) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	args := []string{"-nostdin", "-v", "error", "-f", "mp4", "-i", path}
	if frames > 0 {
		args = append(args, "-frames:v", strconv.Itoa(frames))
	}
	args = append(args, "-f", "null", "-")
	out, err := exec.CommandContext(ctx, "ffmpeg", args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func requireHybridFFmpeg(t *testing.T) {
	t.Helper()
	requireFFmpeg(t)
	if hybridFragmentedSupported() {
		return
	}
	if os.Getenv("SIMPLENVR_REQUIRE_HYBRID") == "1" {
		t.Fatal("this FFmpeg has no hybrid_fragmented flag")
	}
	t.Skip("this FFmpeg has no hybrid_fragmented flag (needs 7.1 or newer)")
}

func waitForFormat(t *testing.T, limit time.Duration, label string, ready func() bool) {
	t.Helper()
	deadline := time.Now().Add(limit)
	for time.Now().Before(deadline) {
		if ready() {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal(label)
}

// formatRun is a real recordContinuousSession reading a looped local file in place of the camera.
type formatRun struct {
	cam           *Camera
	pidsDir, real string
	cancel        context.CancelFunc
	done          chan error
	finished      bool
	err           error
}

func startFormatRun(t *testing.T, format string, seconds int) *formatRun {
	t.Helper()
	media := runtimeStorageMedia(t)
	pidsDir, real := installActiveRecorderFixture(t, media)
	t.Setenv(recordingFormatEnv, format)
	cam := &Camera{ID: "format", Name: "Format", RecordDir: t.TempDir(), RTSPUrl: "rtsp://simplenvr-fixture"}
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Second)
	run := &formatRun{cam: cam, pidsDir: pidsDir, real: real, cancel: cancel, done: make(chan error, 1)}
	go func() { run.done <- recordContinuousSession(ctx, cam, seconds) }()
	t.Cleanup(func() {
		cancel()
		if !run.finished {
			select {
			case <-run.done:
			case <-time.After(40 * time.Second):
			}
		}
	})
	return run
}

func (r *formatRun) wait(t *testing.T, limit time.Duration) error {
	t.Helper()
	if r.finished {
		return r.err
	}
	select {
	case r.err = <-r.done:
		r.finished = true
	case <-time.After(limit):
		t.Fatal("recorder session did not end")
	}
	return r.err
}

func (r *formatRun) openTemporaries() []string {
	files, _ := filepath.Glob(filepath.Join(r.cam.RecordDir, "*.mp4.tmp"))
	return files
}

func (r *formatRun) retained() (published, temporary []string) {
	published, _ = filepath.Glob(filepath.Join(r.cam.RecordDir, "*", "*_partial.mp4"))
	return published, r.openTemporaries()
}

// waitReadableTemporary waits until the open file can be decoded while FFmpeg is still writing it.
func (r *formatRun) waitReadableTemporary(t *testing.T) string {
	t.Helper()
	var open string
	waitForFormat(t, 90*time.Second, "the open file never became readable while FFmpeg was writing it", func() bool {
		for _, file := range r.openTemporaries() {
			if decodeFile(file, 1) == nil {
				open = file
				return true
			}
		}
		return false
	})
	return open
}

func TestHybridFinishedSegmentIsRegularMP4(t *testing.T) {
	requireHybridFFmpeg(t)
	run := startFormatRun(t, "hybrid", 5)
	var finished string
	waitForFormat(t, 100*time.Second, "no hybrid segment was closed and published", func() bool {
		files, _ := filepath.Glob(filepath.Join(run.cam.RecordDir, "????????", "*.mp4"))
		for _, file := range files {
			if !strings.HasSuffix(file, "_partial.mp4") {
				finished = file
				return true
			}
		}
		return false
	})
	boxes, err := topLevelBoxes(finished)
	t.Logf("top-level boxes of a finished hybrid segment: %v (err %v)", boxes, err)
	if err != nil {
		t.Errorf("box structure: %v", err)
	}
	if len(boxes) == 0 || boxes[0] != "ftyp" {
		t.Fatalf("file does not start with ftyp: %v", boxes)
	}
	counts := map[string]int{}
	for _, kind := range boxes {
		counts[kind]++
	}
	if counts["moov"] != 1 {
		t.Errorf("want exactly one moov, got %d: %v", counts["moov"], boxes)
	}
	if counts["moof"] != 0 {
		t.Errorf("the finished file is still fragmented: %v", boxes)
	}
	if err := decodeFile(finished, 0); err != nil {
		t.Errorf("finished file does not decode: %v", err)
	}
	if seconds, err := measureFileDuration(finished); err != nil || seconds < 1 {
		t.Errorf("finished file duration %v, %v", seconds, err)
	}
}

func TestHybridOpenSegmentReadableWhileRecording(t *testing.T) {
	requireHybridFFmpeg(t)
	run := startFormatRun(t, "hybrid", 600)
	open := run.waitReadableTemporary(t)
	boxes, err := topLevelBoxes(open)
	t.Logf("top-level boxes of the open hybrid file: %v (err %v)", boxes, err)
	if len(boxes) == 0 || boxes[0] != "ftyp" {
		t.Fatalf("open file does not start with ftyp: %v", boxes)
	}
}

// The claim that justifies the format: a killed FFmpeg no longer loses the open file, and everything that could
// be read from it before the kill is still there afterwards.
func TestKilledHybridSegmentIsPlayable(t *testing.T) {
	requireHybridFFmpeg(t)
	run := startFormatRun(t, "hybrid", 600)
	open := run.waitReadableTemporary(t)
	waitForFormat(t, 90*time.Second, "the open file never reached three fragments", func() bool { return moofCount(open) >= 3 })
	before, err := videoPacketCount(open)
	if err != nil || before < 2 {
		t.Fatalf("video packets readable before the kill: %d, %v", before, err)
	}
	pids := activeRecorderPIDs(t, run.pidsDir, run.real, 1)
	if err := syscall.Kill(pids[0], syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	_ = run.wait(t, 40*time.Second)
	_ = recoverStampedCameraTemps(context.Background(), run.cam.RecordDir, validateRecording)
	published, temporary := run.retained()
	if len(published) != 1 {
		t.Fatalf("the killed segment should be published as one partial recording, got published=%v temporary=%v", published, temporary)
	}
	boxes, boxErr := topLevelBoxes(published[0])
	after, err := videoPacketCount(published[0])
	if err != nil {
		t.Fatalf("the recovered partial cannot be read: %v", err)
	}
	t.Logf("video packets readable before the kill: %d, in the recovered partial: %d; top-level boxes %v (err %v)", before, after, boxes, boxErr)
	if after < before {
		t.Errorf("recovery lost footage that was readable before the kill: %d packets before, %d after", before, after)
	}
	if err := decodeFile(published[0], 0); err != nil {
		t.Errorf("the recovered partial does not decode: %v", err)
	}
}

// Control for the claim above: what the current faststart format leaves after the same kill. It reports and
// never fails.
func TestKilledFaststartControl(t *testing.T) {
	requireFFmpeg(t)
	run := startFormatRun(t, "faststart", 600)
	waitForFormat(t, 60*time.Second, "the faststart recorder never wrote its open file", func() bool {
		return activeRecorderWriting(filepath.Join(run.cam.RecordDir, "*.mp4.tmp"))
	})
	pids := activeRecorderPIDs(t, run.pidsDir, run.real, 1)
	if err := syscall.Kill(pids[0], syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	_ = run.wait(t, 40*time.Second)
	_ = recoverStampedCameraTemps(context.Background(), run.cam.RecordDir, validateRecording)
	published, temporary := run.retained()
	t.Logf("control, faststart after a kill: published=%v temporary=%v", published, temporary)
	for _, file := range append(published, temporary...) {
		t.Logf("%s decodes: %v", filepath.Base(file), decodeFile(file, 0))
	}
}

func formatEnv(name, fallback string) string {
	if value := os.Getenv(name); value != "" {
		return value
	}
	return fallback
}

func firstOutputLine(output []byte) string {
	text := strings.TrimSpace(string(output))
	if i := strings.IndexByte(text, '\n'); i >= 0 {
		text = text[:i]
	}
	if len(text) > 200 {
		text = text[:200]
	}
	return text
}

type formatSample struct {
	wall, firstFrame, sizeMB float64
	layout                   string
}

// measureFormatOnce remuxes the whole source into one segment with the recorder's segment muxer options.
func measureFormatOnce(ctx context.Context, source, out, options string, segmentSeconds int) (formatSample, error) {
	if err := os.MkdirAll(out, 0o755); err != nil {
		return formatSample{}, err
	}
	defer os.RemoveAll(out)
	args := []string{"-hide_banner", "-loglevel", "error", "-nostdin", "-i", source, "-map", "0:v:0", "-c", "copy", "-f", "segment", "-segment_time", strconv.Itoa(segmentSeconds), "-segment_format", "mp4"}
	if options != "" {
		args = append(args, "-segment_format_options", options)
	}
	args = append(args, "-reset_timestamps", "1", filepath.Join(out, "segment_%03d.mp4"))
	started := time.Now()
	output, err := exec.CommandContext(ctx, "ffmpeg", args...).CombinedOutput()
	sample := formatSample{wall: time.Since(started).Seconds()}
	if err != nil {
		return sample, fmt.Errorf("%w: %s", err, firstOutputLine(output))
	}
	files, _ := filepath.Glob(filepath.Join(out, "segment_*.mp4"))
	if len(files) != 1 {
		return sample, fmt.Errorf("want one segment, got %d", len(files))
	}
	info, err := os.Stat(files[0])
	if err != nil {
		return sample, err
	}
	sample.sizeMB = float64(info.Size()) / (1 << 20)
	boxes, _ := topLevelBoxes(files[0])
	sample.layout = strings.Join(boxes, " ")
	started = time.Now()
	if err := decodeFile(files[0], 1); err != nil {
		return sample, err
	}
	sample.firstFrame = time.Since(started).Seconds()
	return sample, nil
}

// Issue 53 measurement, not a regression test. Skipped unless SIMPLENVR_MEASURE_FORMAT=1.
//
// A synthetic source is remuxed into one segment with each format's muxer options, so the wall time covers the
// work done when a file closes: nothing for plain, the index rewrite for faststart, the conversion for hybrid.
// It uses the local disk, a warm page cache and no camera, network or browser, so it compares the formats with
// each other and is not a prediction for a real deployment.
func TestMeasureRecordingFormat(t *testing.T) {
	if os.Getenv("SIMPLENVR_MEASURE_FORMAT") != "1" {
		t.Skip("set SIMPLENVR_MEASURE_FORMAT=1 to run the recording format measurement")
	}
	requireFFmpeg(t)
	seconds := measureEnvInt("SIMPLENVR_MEASURE_FORMAT_SECONDS", 300)
	runs := measureEnvInt("SIMPLENVR_MEASURE_FORMAT_RUNS", 3)
	size := formatEnv("SIMPLENVR_MEASURE_FORMAT_SIZE", "1920x1080")
	rate := formatEnv("SIMPLENVR_MEASURE_FORMAT_RATE", "8M")
	dir := t.TempDir()
	source := filepath.Join(dir, "source.mp4")
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Minute)
	defer cancel()
	generate := exec.CommandContext(ctx, "ffmpeg", "-hide_banner", "-loglevel", "error", "-nostdin", "-f", "lavfi",
		"-i", "testsrc2=size="+size+":rate=25,noise=alls=30:allf=t", "-t", strconv.Itoa(seconds),
		"-c:v", "libx264", "-pix_fmt", "yuv420p", "-preset", "ultrafast", "-b:v", rate, "-maxrate", rate, "-bufsize", rate,
		"-g", "50", "-keyint_min", "50", "-sc_threshold", "0", "-y", source)
	if out, err := generate.CombinedOutput(); err != nil {
		t.Fatalf("cannot create the source: %v %s", err, firstOutputLine(out))
	}
	version := "unknown"
	if out, err := exec.Command("ffmpeg", "-version").Output(); err == nil {
		version = strings.SplitN(string(out), "\n", 2)[0]
	}
	variants := []struct {
		name, options string
		hybrid        bool
	}{
		{"plain (index at the end, no faststart)", "", false},
		{"faststart (current)", "movflags=+faststart", false},
		{"hybrid", "movflags=" + hybridMovflags, true},
	}
	var table strings.Builder
	for _, v := range variants {
		if v.hybrid && !hybridFragmentedSupported() {
			fmt.Fprintf(&table, "| %s | not supported by this FFmpeg | - | - | - |\n", v.name)
			continue
		}
		var walls, firstFrames []float64
		sizeMB, layout, failure := 0.0, "", ""
		for i := 0; i < runs; i++ {
			sample, err := measureFormatOnce(ctx, source, filepath.Join(dir, fmt.Sprintf("run-%d", i)), v.options, seconds*2)
			if err != nil {
				failure = err.Error()
				break
			}
			walls = append(walls, sample.wall)
			firstFrames = append(firstFrames, sample.firstFrame)
			sizeMB, layout = sample.sizeMB, sample.layout
		}
		if failure != "" {
			fmt.Fprintf(&table, "| %s | failed: %s | - | - | - |\n", v.name, strings.ReplaceAll(failure, "|", "/"))
			continue
		}
		fmt.Fprintf(&table, "| %s | %s | %.1f | %s | %s |\n", v.name, measureStats(walls), sizeMB, layout, measureStats(firstFrames))
	}

	var report strings.Builder
	fmt.Fprintf(&report, "### Recording format measurement (synthetic source)\n\n%s\n\n", version)
	fmt.Fprintf(&report, "Source: %s, 25 fps, 2 s keyframes, %s, %d s. Each variant remuxes the whole source into one segment with the recorder's segment muxer options, %d runs. Seconds and MiB.\n\n", size, rate, seconds, runs)
	report.WriteString("| Variant | Remux wall time (min / median / max) | File size | Top-level boxes | Local first-frame decode (min / median / max) |\n|---|---|---|---|---|\n")
	report.WriteString(table.String())
	report.WriteString("\nLimits: local disk with a warm page cache, no camera, no network and no browser. The first-frame figure is FFmpeg opening a local file, not a browser fetching it through the private route. Compare the variants with each other, not with a real deployment.\n")
	t.Log("\n" + report.String())
	if path := os.Getenv("SIMPLENVR_MEASURE_REPORT"); path != "" {
		if err := os.WriteFile(path, []byte(report.String()), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}
