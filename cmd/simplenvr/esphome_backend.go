package main

import (
	"context"
	"errors"
	"time"

	"simplenvr/internal/esphome"
)

// The directory whose filesystem the storage sensor reports. It is the directory
// that holds cameras.json.
const esphomeStorageDir = "/recordings"

const esphomeStorageFreeID = "recording_storage_free"

var errESPHomeUnknownSwitch = errors.New("unknown recording switch")

// esphomeBackend gives the ESPHome server its entities and runs its commands by
// calling the same functions the web interface uses. It holds no state of its own.
//
// Per camera: a switch for recording (the same intent the Start and Stop buttons
// change), a problem sensor that is on while a continuous recording is failing,
// and the recording mode as text. For the server: the share of free space on the
// recording filesystem.
type esphomeBackend struct {
	n          *NVR
	worker     recordingWorker
	check      func(string) error
	persist    func() error
	health     func(*Camera) continuousRecordingNotice
	fsStats    func(string) (recordingFilesystemStats, error)
	storageDir string
}

func newESPHomeBackend(n *NVR) *esphomeBackend {
	return &esphomeBackend{
		n:          n,
		worker:     runRecordingWorker,
		check:      checkRecordingStorage,
		persist:    n.save,
		health:     snapshotContinuousHealth,
		fsStats:    readRecordingFilesystemStats,
		storageDir: esphomeStorageDir,
	}
}

// The object id of a camera entity is made from the camera's random id, never from
// its name, so renaming a camera does not make Home Assistant forget the entity.
func esphomeObjectID(cameraID, suffix string) string {
	return "camera_" + cameraID + "_" + suffix
}

type esphomeCameraSnapshot struct {
	cam       *Camera
	id, name  string
	recording bool
	mode      RecordingMode
	refused   bool
}

// snapshot copies what is needed under n.mu and releases it before anything else
// happens, so no other lock is taken while it is held.
func (b *esphomeBackend) snapshot() []esphomeCameraSnapshot {
	b.n.mu.RLock()
	defer b.n.mu.RUnlock()
	out := make([]esphomeCameraSnapshot, 0, len(b.n.cameraOrder))
	for _, id := range b.n.cameraOrder {
		cam := b.n.cameras[id]
		if cam == nil {
			continue
		}
		out = append(out, esphomeCameraSnapshot{cam: cam, id: cam.ID, name: cam.Name, recording: cam.IsRecording, mode: cam.RecordingMode, refused: cam.startRefused != nil})
	}
	return out
}

func (b *esphomeBackend) Entities() []esphome.Entity {
	snaps := b.snapshot()
	out := make([]esphome.Entity, 0, len(snaps)*3+1)
	for _, s := range snaps {
		name := s.name
		if name == "" {
			name = s.id
		}
		out = append(out,
			esphome.Entity{ObjectID: esphomeObjectID(s.id, "recording"), Name: name + " recording", Kind: esphome.KindSwitch, Icon: "mdi:record-rec"},
			esphome.Entity{ObjectID: esphomeObjectID(s.id, "problem"), Name: name + " recording problem", Kind: esphome.KindBinarySensor, DeviceClass: "problem"},
			esphome.Entity{ObjectID: esphomeObjectID(s.id, "mode"), Name: name + " recording mode", Kind: esphome.KindTextSensor, Icon: "mdi:cog", Diagnostic: true},
		)
	}
	out = append(out, esphome.Entity{
		ObjectID: esphomeStorageFreeID, Name: "Recording storage free", Kind: esphome.KindSensor,
		Unit: "%", AccuracyDecimals: 1, MeasurementClass: true, Diagnostic: true,
		MinInterval: time.Minute, Epsilon: 1,
	})
	return out
}

func (b *esphomeBackend) States() map[string]esphome.State {
	snaps := b.snapshot()
	out := make(map[string]esphome.State, len(snaps)*3+1)
	for _, s := range snaps {
		// As in the camera list, a continuous recording that is running has health,
		// and any camera can still be waiting for storage after a restart.
		problem := s.recording && s.refused
		if !problem && s.recording && s.mode == ModeContinuous {
			problem = b.health(s.cam).Code != ""
		}
		out[esphomeObjectID(s.id, "recording")] = esphome.State{Known: true, On: s.recording}
		out[esphomeObjectID(s.id, "problem")] = esphome.State{Known: true, On: problem}
		out[esphomeObjectID(s.id, "mode")] = esphome.State{Known: true, Text: string(s.mode)}
	}
	if st, err := b.fsStats(b.storageDir); err == nil && st.Blocks > 0 {
		out[esphomeStorageFreeID] = esphome.State{Known: true, Number: float32(float64(st.Available) / float64(st.Blocks) * 100)}
	}
	return out
}

func (b *esphomeBackend) cameraForSwitch(objectID string) (string, bool) {
	b.n.mu.RLock()
	defer b.n.mu.RUnlock()
	for id, cam := range b.n.cameras {
		if cam != nil && esphomeObjectID(cam.ID, "recording") == objectID {
			return id, true
		}
	}
	return "", false
}

// SetSwitch starts or stops recording exactly as the web interface does, including
// storage admission and saving the recording intent. When ctx ends first the
// change is not undone; it finishes in the background and the next state shows it.
func (b *esphomeBackend) SetSwitch(ctx context.Context, objectID string, on bool) error {
	cameraID, ok := b.cameraForSwitch(objectID)
	if !ok {
		return errESPHomeUnknownSwitch
	}
	action := "stop"
	if on {
		action = "start"
	}
	done := make(chan error, 1)
	go func() {
		done <- b.n.transitionRecordingAndSave(cameraID, action, "", b.worker, b.check, b.persist)
	}()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}
