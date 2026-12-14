package main

import (
	"context"
	"errors"
	"regexp"
	"testing"

	"simplenvr/internal/esphome"
)

func testESPHomeNVR(cams ...*Camera) *NVR {
	n := &NVR{cameras: make(map[string]*Camera), events: []Event{}}
	for _, c := range cams {
		n.cameras[c.ID] = c
		n.cameraOrder = append(n.cameraOrder, c.ID)
	}
	return n
}

func testESPHomeBackend(n *NVR) *esphomeBackend {
	return &esphomeBackend{
		n: n,
		worker: func(ctx context.Context, cam *Camera, _ RecordingMode) {
			<-ctx.Done()
			cam.recordWG.Done()
		},
		check:      func(string) error { return nil },
		persist:    func() error { return nil },
		health:     func(*Camera) continuousRecordingNotice { return continuousRecordingNotice{} },
		fsStats:    func(string) (recordingFilesystemStats, error) { return recordingFilesystemStats{Blocks: 1000, Available: 250}, nil },
		storageDir: "/recordings",
	}
}

func cameraRecording(n *NVR, cam *Camera) bool {
	n.mu.RLock()
	defer n.mu.RUnlock()
	return cam.IsRecording
}

func TestESPHomeBackendEntities(t *testing.T) {
	n := testESPHomeNVR(
		&Camera{ID: "id_aaa", Name: "Front door", RecordingMode: ModeContinuous},
		&Camera{ID: "id_bbb", Name: "", RecordingMode: ModeEventBased},
	)
	es := testESPHomeBackend(n).Entities()
	want := []struct {
		id   string
		kind esphome.Kind
	}{
		{"camera_id_aaa_recording", esphome.KindSwitch},
		{"camera_id_aaa_problem", esphome.KindBinarySensor},
		{"camera_id_aaa_mode", esphome.KindTextSensor},
		{"camera_id_bbb_recording", esphome.KindSwitch},
		{"camera_id_bbb_problem", esphome.KindBinarySensor},
		{"camera_id_bbb_mode", esphome.KindTextSensor},
		{"recording_storage_free", esphome.KindSensor},
	}
	if len(es) != len(want) {
		t.Fatalf("got %d entities, want %d: %+v", len(es), len(want), es)
	}
	valid := regexp.MustCompile(`^[a-z0-9_]{1,120}$`)
	for i, w := range want {
		if es[i].ObjectID != w.id || es[i].Kind != w.kind {
			t.Errorf("entity %d = %s/%d, want %s/%d", i, es[i].ObjectID, es[i].Kind, w.id, w.kind)
		}
		if !valid.MatchString(es[i].ObjectID) {
			t.Errorf("object id %q is not valid", es[i].ObjectID)
		}
	}
	if es[0].Name != "Front door recording" {
		t.Errorf("name = %q", es[0].Name)
	}
	if es[3].Name != "id_bbb recording" {
		t.Errorf("a camera without a name is shown by its id: %q", es[3].Name)
	}
	if es[1].DeviceClass != "problem" {
		t.Errorf("problem sensor device class = %q", es[1].DeviceClass)
	}
}

func TestESPHomeBackendObjectIDDoesNotUseTheName(t *testing.T) {
	cam := &Camera{ID: "id_aaa", Name: "Before", RecordingMode: ModeContinuous}
	n := testESPHomeNVR(cam)
	b := testESPHomeBackend(n)
	before := b.Entities()[0].ObjectID
	n.mu.Lock()
	cam.Name = "After"
	n.mu.Unlock()
	if after := b.Entities()[0].ObjectID; after != before {
		t.Fatalf("renaming changed the object id from %q to %q", before, after)
	}
}

func TestESPHomeBackendStates(t *testing.T) {
	a := &Camera{ID: "id_aaa", RecordingMode: ModeContinuous, IsRecording: true}
	b2 := &Camera{ID: "id_bbb", RecordingMode: ModeEventBased, IsRecording: true}
	c := &Camera{ID: "id_ccc", RecordingMode: ModeContinuous}
	n := testESPHomeNVR(a, b2, c)
	b := testESPHomeBackend(n)
	b.health = func(cam *Camera) continuousRecordingNotice {
		if cam == a || cam == b2 || cam == c {
			return continuousRecordingNotice{Code: "recorder_failed"}
		}
		return continuousRecordingNotice{}
	}
	st := b.States()

	if s := st["camera_id_aaa_recording"]; !s.Known || !s.On {
		t.Errorf("a: switch = %+v", s)
	}
	if s := st["camera_id_aaa_problem"]; !s.Known || !s.On {
		t.Errorf("a: a failing continuous recording must be a problem: %+v", s)
	}
	if s := st["camera_id_aaa_mode"]; !s.Known || s.Text != "continuous" {
		t.Errorf("a: mode = %+v", s)
	}
	if s := st["camera_id_bbb_problem"]; !s.Known || s.On {
		t.Errorf("b: health is only read for continuous recording: %+v", s)
	}
	if s := st["camera_id_bbb_mode"]; s.Text != "event_based" {
		t.Errorf("b: mode = %+v", s)
	}
	if s := st["camera_id_ccc_recording"]; !s.Known || s.On {
		t.Errorf("c: switch = %+v", s)
	}
	if s := st["camera_id_ccc_problem"]; !s.Known || s.On {
		t.Errorf("c: a camera that is not recording has no problem: %+v", s)
	}
	if s := st["recording_storage_free"]; !s.Known || s.Number != 25 {
		t.Errorf("storage free = %+v", s)
	}
}

func TestESPHomeBackendStorageUnknownWhenUnreadable(t *testing.T) {
	b := testESPHomeBackend(testESPHomeNVR())
	b.fsStats = func(string) (recordingFilesystemStats, error) { return recordingFilesystemStats{}, errStorageUnavailable }
	if _, ok := b.States()["recording_storage_free"]; ok {
		t.Fatal("an unreadable filesystem must be unknown, not a number")
	}
	b.fsStats = func(string) (recordingFilesystemStats, error) { return recordingFilesystemStats{}, nil }
	if _, ok := b.States()["recording_storage_free"]; ok {
		t.Fatal("a filesystem with no blocks must be unknown")
	}
}

func TestESPHomeBackendSwitchStartsAndStopsRecording(t *testing.T) {
	cam := &Camera{ID: "id_aaa", Name: "A", RecordingMode: ModeContinuous}
	n := testESPHomeNVR(cam)
	t.Cleanup(func() { stopManagedCamera(n, cam) })
	b := testESPHomeBackend(n)
	persisted := 0
	b.persist = func() error { persisted++; return nil }
	id := "camera_id_aaa_recording"

	if err := b.SetSwitch(context.Background(), id, true); err != nil {
		t.Fatalf("start: %v", err)
	}
	if !cameraRecording(n, cam) {
		t.Fatal("camera is not recording after the switch was turned on")
	}
	if s := b.States()[id]; !s.Known || !s.On {
		t.Fatalf("switch state after start = %+v", s)
	}

	if err := b.SetSwitch(context.Background(), id, false); err != nil {
		t.Fatalf("stop: %v", err)
	}
	if cameraRecording(n, cam) {
		t.Fatal("camera still recording after the switch was turned off")
	}
	if s := b.States()[id]; !s.Known || s.On {
		t.Fatalf("switch state after stop = %+v", s)
	}
	if persisted != 2 {
		t.Fatalf("recording intent was saved %d times, want 2", persisted)
	}
}

func TestESPHomeBackendSwitchRefusals(t *testing.T) {
	off := &Camera{ID: "id_off", RecordingMode: ModeNoRecording}
	n := testESPHomeNVR(off)
	b := testESPHomeBackend(n)

	if err := b.SetSwitch(context.Background(), "camera_id_off_recording", true); !errors.Is(err, errRecordingDisabled) {
		t.Errorf("camera with recording disabled: got %v", err)
	}
	if cameraRecording(n, off) {
		t.Error("a refused command started recording")
	}
	if err := b.SetSwitch(context.Background(), "camera_id_missing_recording", true); !errors.Is(err, errESPHomeUnknownSwitch) {
		t.Errorf("unknown camera: got %v", err)
	}
	if err := b.SetSwitch(context.Background(), "camera_id_off_problem", true); !errors.Is(err, errESPHomeUnknownSwitch) {
		t.Errorf("an entity that is not a switch: got %v", err)
	}

	b.check = func(string) error { return errStorageUnavailable }
	on := &Camera{ID: "id_on", RecordingMode: ModeContinuous}
	n.mu.Lock()
	n.cameras[on.ID] = on
	n.cameraOrder = append(n.cameraOrder, on.ID)
	n.mu.Unlock()
	if err := b.SetSwitch(context.Background(), "camera_id_on_recording", true); !errors.Is(err, errStorageUnavailable) {
		t.Errorf("storage admission failure: got %v", err)
	}
	if cameraRecording(n, on) {
		t.Error("recording started although storage admission failed")
	}
}

func TestESPHomeBackendSwitchReportsAFailedSave(t *testing.T) {
	cam := &Camera{ID: "id_aaa", RecordingMode: ModeContinuous}
	n := testESPHomeNVR(cam)
	t.Cleanup(func() { stopManagedCamera(n, cam) })
	b := testESPHomeBackend(n)
	b.persist = func() error { return errors.New("disk full") }
	if err := b.SetSwitch(context.Background(), "camera_id_aaa_recording", true); !errors.Is(err, errRecordingPersistence) {
		t.Fatalf("got %v, want a persistence error", err)
	}
}

func TestESPHomeBackendSwitchGivesUpWaitingWhenTheContextEnds(t *testing.T) {
	cam := &Camera{ID: "id_aaa", RecordingMode: ModeContinuous}
	n := testESPHomeNVR(cam)
	t.Cleanup(func() { stopManagedCamera(n, cam) })
	b := testESPHomeBackend(n)
	release := make(chan struct{})
	b.check = func(string) error { <-release; return nil }
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := b.SetSwitch(ctx, "camera_id_aaa_recording", true)
	close(release)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v, want context.Canceled", err)
	}
}
