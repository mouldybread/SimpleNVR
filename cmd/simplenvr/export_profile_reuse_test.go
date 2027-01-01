package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Count only the profile command, not duration, IDR configuration or packet probes.
func countExportProfiles(t *testing.T) func() []string {
	t.Helper()
	real, err := exec.LookPath("ffprobe")
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	log := filepath.Join(bin, "profiles")
	t.Setenv("PROFILE_COUNT_LOG", log)
	t.Setenv("REAL_PROFILE_PROBE", real)
	t.Setenv("PROFILE_FIXTURE", "")
	script := `#!/bin/sh
case "$*" in
 *stream=codec_type,codec_name,codec_tag_string,*)
  readlink /proc/self/fd/3 >> "$PROFILE_COUNT_LOG" || exit 2
  case "$PROFILE_FIXTURE" in
   missing) echo '{"streams":[]}'; exit 0;;
   audio) echo '{"streams":[{"codec_type":"video","codec_name":"h264","width":256,"height":144,"pix_fmt":"yuv420p"},{"codec_type":"audio","codec_name":"aac","channels":1,"sample_rate":"0"}]}'; exit 0;;
  esac;;
esac
exec "$REAL_PROFILE_PROBE" "$@"
`
	if err := os.WriteFile(filepath.Join(bin, "ffprobe"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	return func() []string {
		t.Helper()
		data, err := os.ReadFile(log)
		if os.IsNotExist(err) {
			return nil
		}
		if err != nil {
			t.Fatal(err)
		}
		return strings.Split(strings.TrimSpace(string(data)), "\n")
	}
}

func TestExportTrimmedCopyProfileLifetime(t *testing.T) {
	requireFFmpeg(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	dir := t.TempDir()
	base := time.Date(2026, 11, 21, 0, 0, 0, 0, time.UTC)
	raw, err := os.ReadFile(shortMediaSource(t, ctx, "part.mp4", 4))
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	for i := range 3 {
		start := base.Add(time.Duration(i) * 4 * time.Second)
		path := scanFixture(t, dir, start, start.Add(4*time.Second), "part")
		if err := os.WriteFile(path, raw, 0600); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, path)
	}
	n := &NVR{cameras: map[string]*Camera{"a": {ID: "a", Name: "Front", RecordDir: dir}}}
	req := exportCreateRequest{CameraID: "a", Mode: "copy", Start: base.Add(time.Second).Format(time.RFC3339), End: base.Add(11 * time.Second).Format(time.RFC3339)}
	calls := countExportProfiles(t)
	t.Run("pin guards", func(t *testing.T) {
		var plan exportPlan
		for _, path := range paths {
			info, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			plan.Parts = append(plan.Parts, exportPlanPart{Clip: recordingInterval{Path: path, Size: info.Size(), identity: info}})
		}
		pins, err := newExportInputPool(1, 3).prepare(ctx, plan.clips())
		if err != nil {
			t.Fatal(err)
		}
		defer pins.Close()
		inputs, err := inspectPlanningInputs(ctx, pins)
		if err != nil {
			t.Fatal(err)
		}
		check := func(testCtx context.Context, want error) {
			t.Helper()
			if _, _, err := inputs.planKeyframeCopy(testCtx, plan); !errors.Is(err, want) || len(calls()) != len(paths) {
				t.Fatal(err, want, calls())
			}
		}
		stopped, stop := context.WithCancel(ctx)
		stop()
		check(stopped, context.Canceled)
		plan.Parts[0], plan.Parts[1] = plan.Parts[1], plan.Parts[0]
		check(ctx, errRecordingChanged)
		plan.Parts[0], plan.Parts[1] = plan.Parts[1], plan.Parts[0]
		saved := inputs.profiles
		inputs.profiles = saved[:2]
		check(ctx, errExportPlanInvalid)
		inputs.profiles = saved
		if err := pins.Close(); err != nil {
			t.Fatal(err)
		}
		check(ctx, errRecordingChanged)
	})
	initial := len(calls())
	stopped, stop := context.WithCancel(ctx)
	stop()
	if _, err := planExistingExportJob(stopped, n, "", req); !errors.Is(err, context.Canceled) || len(calls()) != initial {
		t.Fatal("canceled plan", err, calls())
	}
	for _, fixture := range []string{"missing", "audio"} {
		t.Run(fixture, func(t *testing.T) {
			t.Setenv("PROFILE_FIXTURE", fixture)
			before := len(calls())
			if _, err := planExistingExportJob(ctx, n, "", req); !errors.Is(err, errPreparedMediaProfile) || len(calls()) != before+1 {
				t.Fatal("invalid profile accepted", err, calls())
			}
		})
	}
	before := len(calls())
	render, err := planExistingExportJob(ctx, n, "", req)
	if err != nil {
		t.Fatal(err)
	}
	planned := calls()[before:]
	if strings.Join(planned, "\n") != strings.Join(paths, "\n") {
		t.Errorf("planned %d profiles, want one per input: %v", len(planned), planned)
	}
	before = len(calls())
	out := preparedMediaOutput(t)
	if err := render(ctx, &boundedExportJobWriter{ctx: ctx, file: out, limit: 16 << 20}); err != nil {
		t.Fatal(err)
	}
	rendered := calls()[before:]
	if strings.Join(rendered, "\n") != strings.Join(append(paths, out.Name()), "\n") {
		t.Fatal("expected fresh render pins and output probe", rendered)
	}
	before = len(calls())
	replacement := filepath.Join(dir, "replacement")
	if err := os.WriteFile(replacement, raw, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(replacement, paths[1]); err != nil {
		t.Fatal(err)
	}
	if err := render(ctx, &boundedExportJobWriter{ctx: ctx, file: preparedMediaOutput(t), limit: 16 << 20}); !errors.Is(err, errRecordingChanged) || len(calls()) != before {
		t.Fatal("replacement not rejected before probe", err, calls())
	}
}
