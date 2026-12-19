package main

import (
	"context"
	"testing"
)

// A session with two segments must tell the registry that it began, that each segment closed, and that it
// ended: four changes of the generation, and no running session afterwards. Other tests share the counter, so
// the count can only be bounded from below.
func TestContinuousSessionKeepsOpenRecordingRegistryCurrent(t *testing.T) {
	t.Setenv(recordingFormatEnv, recordingFormatHybrid)
	old := hybridFragmentedSupported
	hybridFragmentedSupported = func() bool { return true }
	defer func() { hybridFragmentedSupported = old }()
	fakeContinuousTools(t, fakeSegmentShell+`printf 'one\n' > "$output"
printf '%s,0.000000,600.400000\n' "$output"
sleep 1
stamp=$(date -u +%Y%m%d_%H%M%S)
second=$(printf '%s' "$pattern" | sed "s/%Y%m%d_%H%M%S/$stamp/")
printf 'two\n' > "$second"
printf '%s,600.400000,1200.800000\n' "$second"
`)
	cam := &Camera{ID: "open-registry", Name: "Front", RecordDir: t.TempDir(), RTSPUrl: "rtsp://fixture"}
	before := openRecordings.generationFor(cam.ID)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	_ = recordContinuousSession(ctx, cam, 600)
	state, ok := openRecordings.current(cam.ID)
	if !ok || state.Running || state.ID != "" {
		t.Fatalf("session left the registry running: %+v", state)
	}
	if state.Generation < before+4 {
		t.Fatalf("generation %d after the session, want at least %d (begin, two segments, end)", state.Generation, before+4)
	}
}
