package proto

import (
	"bytes"
	"errors"
	"reflect"
	"testing"
)

func TestEntityFixedBytes(t *testing.T) {
	cases := []struct {
		name string
		m    Message
		want []byte
	}{
		{"switch command", &SwitchCommandRequest{Key: 0x01020304, State: true}, []byte{0x0d, 4, 3, 2, 1, 0x10, 1}},
		{"switch state", &SwitchStateResponse{Key: 5, State: true}, []byte{0x0d, 5, 0, 0, 0, 0x10, 1}},
		{"sensor state", &SensorStateResponse{Key: 1, State: 1.5}, []byte{0x0d, 1, 0, 0, 0, 0x15, 0, 0, 0xc0, 0x3f}},
		{"binary sensor state", &BinarySensorStateResponse{Key: 1, State: true, MissingState: true}, []byte{0x0d, 1, 0, 0, 0, 0x10, 1, 0x18, 1}},
		{"text sensor state", &TextSensorStateResponse{Key: 1, State: "ok"}, []byte{0x0d, 1, 0, 0, 0, 0x12, 2, 'o', 'k'}},
		{"switch info", &ListEntitiesSwitchResponse{ObjectID: "a", Key: 1, Name: "A"}, []byte{0x0a, 1, 'a', 0x15, 1, 0, 0, 0, 0x1a, 1, 'A'}},
		{"sensor info", &ListEntitiesSensorResponse{ObjectID: "s", Key: 2, Name: "S", UnitOfMeasurement: "%", AccuracyDecimals: 1},
			[]byte{0x0a, 1, 's', 0x15, 2, 0, 0, 0, 0x1a, 1, 'S', 0x32, 1, '%', 0x38, 1}},
	}
	for _, c := range cases {
		if got := marshal(t, c.m); !bytes.Equal(got, c.want) {
			t.Errorf("%s: got %x, want %x", c.name, got, c.want)
		}
	}
}

func TestEntityRoundTrip(t *testing.T) {
	cases := []Message{
		&ListEntitiesBinarySensorResponse{ObjectID: "camera_id_1_problem", Key: 0xdeadbeef, Name: "Recording problem", DeviceClass: "problem", IsStatus: true, DisabledByDefault: true, Icon: "mdi:alert", EntityCategory: EntityCategoryDiagnostic},
		&ListEntitiesSensorResponse{ObjectID: "disk_used", Key: 7, Name: "Disk used", Icon: "mdi:harddisk", UnitOfMeasurement: "%", AccuracyDecimals: 1, ForceUpdate: true, DeviceClass: "", StateClass: StateClassMeasurement, DisabledByDefault: true, EntityCategory: EntityCategoryDiagnostic},
		&ListEntitiesSwitchResponse{ObjectID: "camera_x_recording", Key: 9, Name: "S\u00e4mple", Icon: "mdi:record", AssumedState: true, DisabledByDefault: true, EntityCategory: EntityCategoryConfig, DeviceClass: "switch"},
		&ListEntitiesTextSensorResponse{ObjectID: "started_at", Key: 3, Name: "Started at", Icon: "mdi:clock", DisabledByDefault: true, EntityCategory: EntityCategoryDiagnostic, DeviceClass: "timestamp"},
		&BinarySensorStateResponse{Key: 0xffffffff, State: true, MissingState: true},
		&SensorStateResponse{Key: 11, State: 42.5, MissingState: true},
		&SensorStateResponse{Key: 11, State: -3.25},
		&SwitchStateResponse{Key: 12, State: true},
		&TextSensorStateResponse{Key: 13, State: "2026-12-15T00:00:00+00:00", MissingState: true},
		&SwitchCommandRequest{Key: 14, State: true},
	}
	for _, m := range cases {
		back := New(m.ID())
		if back == nil || reflect.TypeOf(back) != reflect.TypeOf(m) {
			t.Fatalf("New(%d) = %T, want %T", m.ID(), back, m)
		}
		if err := back.Unmarshal(marshal(t, m)); err != nil {
			t.Fatalf("%T: Unmarshal: %v", m, err)
		}
		if !reflect.DeepEqual(back, m) {
			t.Errorf("%T: round trip changed %+v into %+v", m, m, back)
		}
	}
}

func TestEntityMessageIDs(t *testing.T) {
	want := map[Message]uint32{
		&ListEntitiesBinarySensorResponse{}: 12, &ListEntitiesSensorResponse{}: 16, &ListEntitiesSwitchResponse{}: 17,
		&ListEntitiesTextSensorResponse{}: 18, &BinarySensorStateResponse{}: 21, &SensorStateResponse{}: 25,
		&SwitchStateResponse{}: 26, &TextSensorStateResponse{}: 27, &SwitchCommandRequest{}: 33,
	}
	for m, id := range want {
		if m.ID() != id {
			t.Errorf("%T.ID() = %d, want %d", m, m.ID(), id)
		}
	}
}

func TestEntityUnmarshalRefusals(t *testing.T) {
	cases := []struct {
		name string
		m    Message
		in   []byte
		want error
	}{
		{"object id over 120 bytes", &ListEntitiesSwitchResponse{}, append([]byte{0x0a, 121}, bytes.Repeat([]byte{'a'}, 121)...), ErrFieldTooLong},
		{"key as varint", &SwitchStateResponse{}, []byte{0x08, 1}, ErrWireType},
		{"truncated key", &SwitchStateResponse{}, []byte{0x0d, 1, 0}, ErrTruncated},
		{"invalid UTF-8 state", &TextSensorStateResponse{}, []byte{0x12, 1, 0xff}, ErrInvalidUTF8},
		{"state as bytes", &SwitchCommandRequest{}, []byte{0x12, 1, 1}, ErrWireType},
		{"float as varint", &SensorStateResponse{}, []byte{0x10, 1}, ErrWireType},
		{"text state over limit", &TextSensorStateResponse{}, append([]byte{0x12, 0x81, 0x08}, bytes.Repeat([]byte{'a'}, MaxTextState+1)...), ErrFieldTooLong},
	}
	for _, c := range cases {
		if err := c.m.Unmarshal(c.in); !errors.Is(err, c.want) {
			t.Errorf("%s: got %v, want %v", c.name, err, c.want)
		}
	}
}

func TestEntityMarshalRefusals(t *testing.T) {
	cases := []struct {
		name string
		m    Message
		want error
	}{
		{"object id too long", &ListEntitiesSensorResponse{ObjectID: string(bytes.Repeat([]byte{'a'}, 121))}, ErrFieldTooLong},
		{"name not UTF-8", &ListEntitiesSwitchResponse{Name: "\xff"}, ErrInvalidUTF8},
		{"text state too long", &TextSensorStateResponse{State: string(bytes.Repeat([]byte{'a'}, MaxTextState+1))}, ErrFieldTooLong},
		{"unit too long", &ListEntitiesSensorResponse{UnitOfMeasurement: string(bytes.Repeat([]byte{'a'}, 64))}, ErrFieldTooLong},
	}
	for _, c := range cases {
		if _, err := c.m.Marshal(); !errors.Is(err, c.want) {
			t.Errorf("%s: got %v, want %v", c.name, err, c.want)
		}
	}
}
