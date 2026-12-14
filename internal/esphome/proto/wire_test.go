package proto

import (
	"bytes"
	"errors"
	"testing"
)

func TestVarintFixedBytes(t *testing.T) {
	cases := []struct {
		v    uint64
		want []byte
	}{
		{0, []byte{0x00}},
		{1, []byte{0x01}},
		{127, []byte{0x7f}},
		{128, []byte{0x80, 0x01}},
		{300, []byte{0xac, 0x02}},
		{1<<64 - 1, []byte{0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0x01}},
	}
	for _, c := range cases {
		if got := AppendVarint(nil, c.v); !bytes.Equal(got, c.want) {
			t.Errorf("AppendVarint(%d) = %x, want %x", c.v, got, c.want)
		}
		r := &Reader{b: c.want, maxLen: MaxPayload}
		got, err := r.varint()
		if err != nil || got != c.v || !r.Done() {
			t.Errorf("varint(%x) = %d, %v, done=%v; want %d", c.want, got, err, r.Done(), c.v)
		}
	}
}

func TestVarintErrors(t *testing.T) {
	overflow := append(bytes.Repeat([]byte{0xff}, 9), 0x02)
	cases := []struct {
		name string
		in   []byte
		want error
	}{
		{"empty", nil, ErrTruncated},
		{"cut", []byte{0x80}, ErrTruncated},
		{"tenth byte too big", overflow, ErrVarintOverflow},
		{"eleven bytes", bytes.Repeat([]byte{0x80}, 11), ErrVarintOverflow},
	}
	for _, c := range cases {
		r := &Reader{b: c.in, maxLen: MaxPayload}
		if _, err := r.varint(); !errors.Is(err, c.want) {
			t.Errorf("%s: got %v, want %v", c.name, err, c.want)
		}
	}
}

func TestReaderRefusals(t *testing.T) {
	cases := []struct {
		name string
		in   []byte
		want error
	}{
		{"field zero", []byte{0x00, 0x01}, ErrBadTag},
		{"start group", []byte{0x0b}, ErrWireType},
		{"end group", []byte{0x0c}, ErrWireType},
		{"wire type 6", []byte{0x0e}, ErrWireType},
		{"wire type 7", []byte{0x0f}, ErrWireType},
		{"fixed32 cut", []byte{0x95, 0x03, 1, 2, 3}, ErrTruncated},
		{"fixed64 cut", []byte{0x99, 0x03, 1, 2, 3, 4, 5, 6, 7}, ErrTruncated},
		{"bytes cut", []byte{0x0a, 0x05, 'a'}, ErrTruncated},
		{"varint value cut", []byte{0x08, 0x80}, ErrTruncated},
	}
	for _, c := range cases {
		err := decode(c.in, func(Field) error { return nil })
		if !errors.Is(err, c.want) {
			t.Errorf("%s: got %v, want %v", c.name, err, c.want)
		}
	}
}

func TestReaderFieldLimit(t *testing.T) {
	r := NewReader([]byte{0x0a, 0x03, 'a', 'b', 'c'}, 2)
	if _, err := r.Next(); !errors.Is(err, ErrFieldTooLong) {
		t.Fatalf("got %v, want ErrFieldTooLong", err)
	}
}

func TestDecodeRefusesOversizedInput(t *testing.T) {
	if err := decode(make([]byte, MaxPayload+1), func(Field) error { return nil }); !errors.Is(err, ErrFieldTooLong) {
		t.Fatalf("got %v, want ErrFieldTooLong", err)
	}
}

func TestWriterSkipsZeroValues(t *testing.T) {
	var w Writer
	w.Uint32(1, 0)
	w.Bool(2, false)
	w.String(3, "", 10)
	got, err := w.Result()
	if err != nil || len(got) != 0 {
		t.Fatalf("got %x, %v; want nothing", got, err)
	}
}

func TestWriterErrors(t *testing.T) {
	var w Writer
	w.String(1, "abc", 2)
	w.Uint32(2, 5)
	if _, err := w.Result(); !errors.Is(err, ErrFieldTooLong) {
		t.Errorf("too long: got %v", err)
	}
	var u Writer
	u.String(1, "\xff", 10)
	if _, err := u.Result(); !errors.Is(err, ErrInvalidUTF8) {
		t.Errorf("utf8: got %v", err)
	}
	var z Writer
	z.Uint32(0, 1)
	if _, err := z.Result(); !errors.Is(err, ErrBadTag) {
		t.Errorf("field 0: got %v", err)
	}
}
