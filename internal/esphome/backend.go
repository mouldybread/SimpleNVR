package esphome

import (
	"context"
	"time"
)

// Kind is the type of an entity.
type Kind int

const (
	KindSensor Kind = iota + 1
	KindTextSensor
	KindBinarySensor
	KindSwitch
)

// Entity describes one entity. ObjectID is the stable identity: it is made of
// lowercase letters, digits and underscores, at most 120 bytes, and never changes
// for the same thing (a camera uses its random id, not its name). The key sent to
// Home Assistant is a hash of it. Text fields are cleaned and cut to the protocol
// limits before they are sent.
type Entity struct {
	ObjectID          string
	Name              string
	Kind              Kind
	Icon              string
	DeviceClass       string
	Unit              string
	AccuracyDecimals  uint32
	MeasurementClass  bool          // sensors: state class "measurement"
	Diagnostic        bool          // entity category "diagnostic"
	DisabledByDefault bool          // shown only when the user turns it on
	MinInterval       time.Duration // least time between two pushed states
	Epsilon           float32       // sensors: least change worth pushing; 0 means any change
}

// State is the value of one entity. Known is false when the value is not known;
// it is then sent as missing, never as a guess.
type State struct {
	Known  bool
	Number float32 // sensors
	Text   string  // text sensors
	On     bool    // binary sensors and switches
}

// Backend is everything the server needs from SimpleNVR. The server never imports
// package main; cmd/simplenvr implements this interface on top of the same
// functions the HTTP routes use.
//
// Entities and States are called often and must be cheap and must not block for
// long. They are never called while the server holds one of its own locks, so an
// implementation may take its own locks freely. SetSwitch may take longer; the
// server gives it a time limit through ctx.
type Backend interface {
	Entities() []Entity
	// States returns the current value of each entity by ObjectID. An entity that is
	// missing from the map is unknown.
	States() map[string]State
	// SetSwitch turns a switch on or off. The server reads the real state afterwards
	// and sends that, not the command.
	SetSwitch(ctx context.Context, objectID string, on bool) error
}
