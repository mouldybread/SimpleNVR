package main

import (
	"context"
	"errors"
	"sync"

	"simplenvr/internal/esphome"
)

// fakeBackend gives the interop server one entity of each kind so aioesphomeapi can
// be checked against all of them. Its names and values are asserted by
// tests/acceptance/esphome_interop_client.py; change both together.
//
// Turning camera A on or off works and moves disk_used by 1, which shows that a
// change is pushed. Turning camera B on always fails, raises the problem sensor and
// adds camera D to the entity list, which shows that a failed command reports the
// real state and that a changed list makes the server close the client.
type fakeBackend struct {
	mu      sync.Mutex
	disk    float32
	problem bool
	cameraA bool
	cameraD bool
}

func newFakeBackend() *fakeBackend { return &fakeBackend{disk: 42.5} }

func (f *fakeBackend) Entities() []esphome.Entity {
	f.mu.Lock()
	defer f.mu.Unlock()
	es := []esphome.Entity{
		{ObjectID: "disk_used", Name: "Disk used", Kind: esphome.KindSensor, Unit: "%", AccuracyDecimals: 1, MeasurementClass: true},
		{ObjectID: "no_reading", Name: "No reading", Kind: esphome.KindSensor, Unit: "V"},
		{ObjectID: "started_at", Name: "Started at", Kind: esphome.KindTextSensor, DeviceClass: "timestamp"},
		{ObjectID: "camera_a_problem", Name: "Recording problem", Kind: esphome.KindBinarySensor, DeviceClass: "problem"},
		{ObjectID: "camera_a_recording", Name: "Camera A recording", Kind: esphome.KindSwitch},
		{ObjectID: "camera_b_recording", Name: "Camera B recording", Kind: esphome.KindSwitch},
	}
	if f.cameraD {
		es = append(es, esphome.Entity{ObjectID: "camera_d_recording", Name: "Camera D recording", Kind: esphome.KindSwitch})
	}
	return es
}

// States leaves no_reading out on purpose: it must reach the client as missing.
func (f *fakeBackend) States() map[string]esphome.State {
	f.mu.Lock()
	defer f.mu.Unlock()
	st := map[string]esphome.State{
		"disk_used":          {Known: true, Number: f.disk},
		"started_at":         {Known: true, Text: "2026-12-15T00:00:00+00:00"},
		"camera_a_problem":   {Known: true, On: f.problem},
		"camera_a_recording": {Known: true, On: f.cameraA},
		"camera_b_recording": {Known: true, On: false},
	}
	if f.cameraD {
		st["camera_d_recording"] = esphome.State{Known: true, On: false}
	}
	return st
}

func (f *fakeBackend) SetSwitch(_ context.Context, id string, on bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch id {
	case "camera_a_recording":
		f.cameraA = on
		f.disk++
		return nil
	case "camera_b_recording":
		f.problem = true
		f.cameraD = true
		return errors.New("camera B cannot record")
	}
	return errors.New("unknown switch")
}
