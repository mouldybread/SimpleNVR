package proto

import (
	"bytes"
	"errors"
	"reflect"
	"testing"
)

func marshal(t *testing.T, m Message) []byte {
	t.Helper()
	b, err := m.Marshal()
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	return b
}

func TestHelloRequestFixedBytes(t *testing.T) {
	m := &HelloRequest{ClientInfo: "HA", APIVersionMajor: 1, APIVersionMinor: 10}
	want := []byte{0x0a, 0x02, 'H', 'A', 0x10, 0x01, 0x18, 0x0a}
	if got := marshal(t, m); !bytes.Equal(got, want) {
		t.Fatalf("got %x, want %x", got, want)
	}
	var back HelloRequest
	if err := back.Unmarshal(want); err != nil || !reflect.DeepEqual(&back, m) {
		t.Fatalf("Unmarshal = %+v, %v", back, err)
	}
}

func TestHelloResponseFixedBytes(t *testing.T) {
	m := &HelloResponse{APIVersionMajor: 1, APIVersionMinor: 19, ServerInfo: "SimpleNVR", Name: "simplenvr-ab12"}
	want := append([]byte{0x08, 0x01, 0x10, 0x13, 0x1a, 0x09}, "SimpleNVR"...)
	want = append(want, 0x22, 0x0e)
	want = append(want, "simplenvr-ab12"...)
	if got := marshal(t, m); !bytes.Equal(got, want) {
		t.Fatalf("got %x, want %x", got, want)
	}
}

func TestDisconnectRequestFixedBytes(t *testing.T) {
	if got := marshal(t, &DisconnectRequest{Reason: 1}); !bytes.Equal(got, []byte{0x08, 0x01}) {
		t.Fatalf("got %x", got)
	}
	if got := marshal(t, &DisconnectRequest{}); len(got) != 0 {
		t.Fatalf("zero reason written: %x", got)
	}
}

func TestDeviceInfoFixedBytes(t *testing.T) {
	if got := marshal(t, &DeviceInfoResponse{APIEncryptionSupported: true}); !bytes.Equal(got, []byte{0x98, 0x01, 0x01}) {
		t.Fatalf("got %x", got)
	}
	if got := marshal(t, &DeviceInfoResponse{Name: "n"}); !bytes.Equal(got, []byte{0x12, 0x01, 'n'}) {
		t.Fatalf("got %x", got)
	}
}

func TestRoundTrip(t *testing.T) {
	cases := []Message{
		&HelloRequest{ClientInfo: "Home Assistant 2026.12", APIVersionMajor: 1, APIVersionMinor: 14, OutgoingConnectionTarget: true},
		&HelloResponse{APIVersionMajor: 1, APIVersionMinor: 19, ServerInfo: "SimpleNVR", Name: "simplenvr-0a1b", KeepaliveInterval: 20},
		&DisconnectRequest{Reason: 1},
		&DeviceInfoResponse{
			Name: "simplenvr-0a1b", MACAddress: "02:AB:CD:EF:01:23", ESPHomeVersion: "2026.11.3",
			CompilationTime: "Dec 14 2026", Model: "SimpleNVR", Manufacturer: "SimpleNVR",
			FriendlyName: "S\u00e4mple NVR", APIEncryptionSupported: true,
		},
		&DisconnectResponse{}, &PingRequest{}, &PingResponse{}, &DeviceInfoRequest{},
		&ListEntitiesRequest{}, &ListEntitiesDoneResponse{}, &SubscribeStatesRequest{},
		&DeviceCapabilitiesRequest{}, &DeviceCapabilitiesResponse{},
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

func TestNewRefusesUnknownIDs(t *testing.T) {
	for _, id := range []uint32{0, 3, 4, 124, 125, 163, 164, 65535} {
		if New(id) != nil {
			t.Errorf("New(%d) returned a message", id)
		}
	}
}

func TestMessageIDs(t *testing.T) {
	want := map[Message]uint32{
		&HelloRequest{}: 1, &HelloResponse{}: 2, &DisconnectRequest{}: 5, &DisconnectResponse{}: 6,
		&PingRequest{}: 7, &PingResponse{}: 8, &DeviceInfoRequest{}: 9, &DeviceInfoResponse{}: 10,
		&ListEntitiesRequest{}: 11, &ListEntitiesDoneResponse{}: 19, &SubscribeStatesRequest{}: 20,
		&DeviceCapabilitiesRequest{}: 149, &DeviceCapabilitiesResponse{}: 150,
	}
	for m, id := range want {
		if m.ID() != id {
			t.Errorf("%T.ID() = %d, want %d", m, m.ID(), id)
		}
	}
}

func TestUnknownFieldsAreSkipped(t *testing.T) {
	base := []byte{0x0a, 0x02, 'H', 'A', 0x10, 0x01, 0x18, 0x0a}
	extra := []byte{
		0x98, 0x06, 0x05, // field 99, varint
		0xa2, 0x06, 0x03, 'a', 'b', 'c', // field 100, bytes
		0x95, 0x03, 1, 2, 3, 4, // field 50, fixed32
		0x99, 0x03, 1, 2, 3, 4, 5, 6, 7, 8, // field 51, fixed64
	}
	in := append(append([]byte{}, base...), extra...)
	var m HelloRequest
	if err := m.Unmarshal(in); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if m.ClientInfo != "HA" || m.APIVersionMajor != 1 || m.APIVersionMinor != 10 {
		t.Fatalf("got %+v", m)
	}
	var e PingRequest
	if err := e.Unmarshal(extra); err != nil {
		t.Fatalf("empty message with unknown fields: %v", err)
	}
}

func TestUnmarshalRefusals(t *testing.T) {
	cases := []struct {
		name string
		m    Message
		in   []byte
		want error
	}{
		{"truncated string", &HelloRequest{}, []byte{0x0a, 0x05, 'a'}, ErrTruncated},
		{"truncated number", &HelloRequest{}, []byte{0x10, 0x80}, ErrTruncated},
		{"string as varint", &HelloRequest{}, []byte{0x08, 0x01}, ErrWireType},
		{"number as string", &HelloRequest{}, []byte{0x12, 0x01, 0x01}, ErrWireType},
		{"number over 32 bits", &HelloRequest{}, []byte{0x10, 0x80, 0x80, 0x80, 0x80, 0x10}, ErrValueRange},
		{"name over 31 bytes", &HelloResponse{}, append([]byte{0x22, 0x20}, bytes.Repeat([]byte{'a'}, 32)...), ErrFieldTooLong},
		{"server info over 32 bytes", &HelloResponse{}, append([]byte{0x1a, 0x21}, bytes.Repeat([]byte{'a'}, 33)...), ErrFieldTooLong},
		{"invalid UTF-8", &HelloResponse{}, []byte{0x22, 0x01, 0xff}, ErrInvalidUTF8},
		{"group", &HelloRequest{}, []byte{0x0b}, ErrWireType},
		{"bad MAC", &DeviceInfoResponse{}, append([]byte{0x1a, 0x11}, "02-AB-CD-EF-01-23"...), ErrBadMAC},
		{"short MAC", &DeviceInfoResponse{}, append([]byte{0x1a, 0x05}, "02:AB"...), ErrBadMAC},
	}
	for _, c := range cases {
		if err := c.m.Unmarshal(c.in); !errors.Is(err, c.want) {
			t.Errorf("%s: got %v, want %v", c.name, err, c.want)
		}
	}
}

func TestUnmarshalLeavesMessageUntouchedOnError(t *testing.T) {
	m := &HelloRequest{ClientInfo: "keep", APIVersionMajor: 7}
	if err := m.Unmarshal([]byte{0x0a, 0x02, 'H', 'A', 0x0b}); err == nil {
		t.Fatal("expected an error")
	}
	if m.ClientInfo != "keep" || m.APIVersionMajor != 7 {
		t.Fatalf("message changed: %+v", m)
	}
}

func TestMarshalRefusals(t *testing.T) {
	cases := []struct {
		name string
		m    Message
		want error
	}{
		{"name too long", &HelloResponse{Name: string(bytes.Repeat([]byte{'a'}, 32))}, ErrFieldTooLong},
		{"server info too long", &HelloResponse{ServerInfo: string(bytes.Repeat([]byte{'a'}, 33))}, ErrFieldTooLong},
		{"friendly name too long", &DeviceInfoResponse{FriendlyName: string(bytes.Repeat([]byte{'a'}, 121))}, ErrFieldTooLong},
		{"manufacturer too long", &DeviceInfoResponse{Manufacturer: string(bytes.Repeat([]byte{'a'}, 21))}, ErrFieldTooLong},
		{"invalid UTF-8", &HelloResponse{Name: "\xff"}, ErrInvalidUTF8},
		{"bad MAC", &DeviceInfoResponse{MACAddress: "not-a-mac"}, ErrBadMAC},
		{"MAC without colons", &DeviceInfoResponse{MACAddress: "02abcdef0123"}, ErrBadMAC},
	}
	for _, c := range cases {
		if _, err := c.m.Marshal(); !errors.Is(err, c.want) {
			t.Errorf("%s: got %v, want %v", c.name, err, c.want)
		}
	}
}
