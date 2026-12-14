package proto

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"testing"
)

func reader(b []byte) *bufio.Reader { return bufio.NewReader(bytes.NewReader(b)) }

func TestAppendFrameFixedBytes(t *testing.T) {
	cases := []struct {
		typ     uint32
		payload []byte
		want    []byte
	}{
		{7, nil, []byte{0x00, 0x00, 0x07}},
		{10, nil, []byte{0x00, 0x00, 0x0a}},
		{1, []byte{0x0a, 0x02, 'H', 'A'}, []byte{0x00, 0x04, 0x01, 0x0a, 0x02, 'H', 'A'}},
		{150, nil, []byte{0x00, 0x00, 0x96, 0x01}},
	}
	for _, c := range cases {
		got, err := AppendFrame(nil, c.typ, c.payload)
		if err != nil || !bytes.Equal(got, c.want) {
			t.Errorf("AppendFrame(%d) = %x, %v; want %x", c.typ, got, err, c.want)
		}
	}
	got, err := AppendFrame(nil, 1, make([]byte, 300))
	if err != nil || !bytes.Equal(got[:4], []byte{0x00, 0xac, 0x02, 0x01}) {
		t.Errorf("300 byte payload header = %x, %v", got[:4], err)
	}
}

func TestFrameRoundTrip(t *testing.T) {
	full := bytes.Repeat([]byte{0x5a}, MaxPayload)
	var stream []byte
	var err error
	for _, f := range []struct {
		typ     uint32
		payload []byte
	}{{1, []byte{1, 2, 3}}, {7, nil}, {MaxMessageType, full}} {
		if stream, err = AppendFrame(stream, f.typ, f.payload); err != nil {
			t.Fatal(err)
		}
	}
	br := reader(stream)
	for _, want := range []struct {
		typ uint32
		len int
	}{{1, 3}, {7, 0}, {MaxMessageType, MaxPayload}} {
		typ, payload, err := ReadFrame(br)
		if err != nil || typ != want.typ || len(payload) != want.len {
			t.Fatalf("ReadFrame = %d, %d bytes, %v; want %d, %d bytes", typ, len(payload), err, want.typ, want.len)
		}
	}
	if _, _, err := ReadFrame(br); err != io.EOF {
		t.Fatalf("after the last frame: got %v, want io.EOF", err)
	}
}

func TestAppendFrameRefusals(t *testing.T) {
	if _, err := AppendFrame(nil, MaxMessageType+1, nil); !errors.Is(err, ErrBadType) {
		t.Errorf("type: got %v", err)
	}
	if _, err := AppendFrame(nil, 1, make([]byte, MaxPayload+1)); !errors.Is(err, ErrFrameTooLarge) {
		t.Errorf("payload: got %v", err)
	}
}

func TestReadFrameRefusals(t *testing.T) {
	tooBig := append([]byte{0x00}, AppendVarint(nil, MaxPayload+1)...)
	tooBig = append(tooBig, 0x01)
	badType := append([]byte{0x00, 0x00}, AppendVarint(nil, MaxMessageType+1)...)
	cases := []struct {
		name string
		in   []byte
		want error
	}{
		{"encrypted indicator", []byte{0x01, 0x00, 0x00}, ErrBadIndicator},
		{"indicator only", []byte{0x00}, ErrTruncated},
		{"size only", []byte{0x00, 0x04}, ErrTruncated},
		{"cut size varint", []byte{0x00, 0x80}, ErrTruncated},
		{"payload cut", []byte{0x00, 0x04, 0x01, 0xaa, 0xbb}, ErrTruncated},
		{"payload too large", tooBig, ErrFrameTooLarge},
		{"type out of range", badType, ErrBadType},
		{"size varint too long", append([]byte{0x00}, bytes.Repeat([]byte{0x80}, 11)...), ErrVarintOverflow},
	}
	for _, c := range cases {
		if _, _, err := ReadFrame(reader(c.in)); !errors.Is(err, c.want) {
			t.Errorf("%s: got %v, want %v", c.name, err, c.want)
		}
	}
	if _, _, err := ReadFrame(reader(nil)); err != io.EOF {
		t.Errorf("empty stream: got %v, want io.EOF", err)
	}
}

func TestFrameCarriesAMessage(t *testing.T) {
	in := &HelloRequest{ClientInfo: "HA", APIVersionMajor: 1, APIVersionMinor: 10}
	body, err := in.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	frame, err := AppendFrame(nil, in.ID(), body)
	if err != nil {
		t.Fatal(err)
	}
	typ, payload, err := ReadFrame(reader(frame))
	if err != nil {
		t.Fatal(err)
	}
	out := New(typ)
	if out == nil {
		t.Fatalf("unknown type %d", typ)
	}
	if err := out.Unmarshal(payload); err != nil {
		t.Fatal(err)
	}
	if got := out.(*HelloRequest); got.ClientInfo != "HA" || got.APIVersionMinor != 10 {
		t.Fatalf("got %+v", got)
	}
}
