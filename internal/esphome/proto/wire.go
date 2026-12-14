// Package proto is a small hand-written protobuf codec for the ESPHome native
// API. It uses the standard library only and has no network code.
package proto

import (
	"encoding/binary"
	"errors"
	"math"
	"unicode/utf8"
)

// WireType is the protobuf wire type of a field.
type WireType uint8

const (
	WireVarint  WireType = 0
	WireFixed64 WireType = 1
	WireBytes   WireType = 2
	WireFixed32 WireType = 5
)

const (
	// MaxFieldNumber is the largest field number protobuf allows.
	MaxFieldNumber = 1<<29 - 1
	// MaxPayload is the largest message payload this codec reads or writes.
	MaxPayload = 64 * 1024
)

var (
	ErrTruncated      = errors.New("proto: truncated data")
	ErrVarintOverflow = errors.New("proto: varint too long")
	ErrBadTag         = errors.New("proto: invalid field tag")
	ErrWireType       = errors.New("proto: unsupported or unexpected wire type")
	ErrFieldTooLong   = errors.New("proto: field too long")
	ErrInvalidUTF8    = errors.New("proto: invalid UTF-8")
	ErrValueRange     = errors.New("proto: value out of range")
)

// AppendVarint appends v as a protobuf varint.
func AppendVarint(b []byte, v uint64) []byte {
	for v >= 0x80 {
		b = append(b, byte(v)|0x80)
		v >>= 7
	}
	return append(b, byte(v))
}

// Writer builds one message. The first error sticks and is returned by Result.
// Zero numbers, false flags and empty strings are not written (proto3).
type Writer struct {
	buf []byte
	err error
}

func (w *Writer) fail(err error) {
	if w.err == nil {
		w.err = err
	}
}

func (w *Writer) tag(field uint32, t WireType) bool {
	if field == 0 || field > MaxFieldNumber {
		w.fail(ErrBadTag)
		return false
	}
	w.buf = AppendVarint(w.buf, uint64(field)<<3|uint64(t))
	return true
}

// Uint32 writes a varint field unless v is zero.
func (w *Writer) Uint32(field, v uint32) {
	if w.err != nil || v == 0 {
		return
	}
	if w.tag(field, WireVarint) {
		w.buf = AppendVarint(w.buf, uint64(v))
	}
}

// Bool writes a varint field when v is true.
func (w *Writer) Bool(field uint32, v bool) {
	if v {
		w.Uint32(field, 1)
	}
}

// String writes a string field. It fails when s is longer than max bytes or is
// not valid UTF-8.
func (w *Writer) String(field uint32, s string, max int) {
	if w.err != nil {
		return
	}
	if len(s) > max {
		w.fail(ErrFieldTooLong)
		return
	}
	if !utf8.ValidString(s) {
		w.fail(ErrInvalidUTF8)
		return
	}
	if s == "" {
		return
	}
	if w.tag(field, WireBytes) {
		w.buf = AppendVarint(w.buf, uint64(len(s)))
		w.buf = append(w.buf, s...)
	}
}

// Result returns the encoded message or the first error.
func (w *Writer) Result() ([]byte, error) {
	if w.err != nil {
		return nil, w.err
	}
	if len(w.buf) > MaxPayload {
		return nil, ErrFieldTooLong
	}
	return w.buf, nil
}

// Field is one decoded field. Varint holds the value of varint and fixed-width
// fields; Bytes holds the content of length-delimited fields and points into
// the input.
type Field struct {
	Num    uint32
	Type   WireType
	Varint uint64
	Bytes  []byte
}

// Uint32 returns a varint field that fits in 32 bits.
func (f Field) Uint32() (uint32, error) {
	if f.Type != WireVarint {
		return 0, ErrWireType
	}
	if f.Varint > math.MaxUint32 {
		return 0, ErrValueRange
	}
	return uint32(f.Varint), nil
}

// Bool returns a varint field as a flag; any non-zero value is true.
func (f Field) Bool() (bool, error) {
	if f.Type != WireVarint {
		return false, ErrWireType
	}
	return f.Varint != 0, nil
}

// String returns a length-delimited field as text of at most max bytes.
func (f Field) String(max int) (string, error) {
	if f.Type != WireBytes {
		return "", ErrWireType
	}
	if len(f.Bytes) > max {
		return "", ErrFieldTooLong
	}
	if !utf8.Valid(f.Bytes) {
		return "", ErrInvalidUTF8
	}
	return string(f.Bytes), nil
}

// Reader walks the fields of one message.
type Reader struct {
	b      []byte
	maxLen int
}

// NewReader returns a Reader over b. No length-delimited field may be longer
// than maxLen bytes.
func NewReader(b []byte, maxLen int) *Reader {
	return &Reader{b: b, maxLen: maxLen}
}

// Done reports whether every byte has been read.
func (r *Reader) Done() bool { return len(r.b) == 0 }

func (r *Reader) varint() (uint64, error) {
	var v uint64
	for i := 0; i < 10; i++ {
		if i >= len(r.b) {
			return 0, ErrTruncated
		}
		c := r.b[i]
		if i == 9 && c > 1 {
			return 0, ErrVarintOverflow
		}
		v |= uint64(c&0x7f) << (7 * uint(i))
		if c < 0x80 {
			r.b = r.b[i+1:]
			return v, nil
		}
	}
	return 0, ErrVarintOverflow
}

// Next reads one field. Groups and unknown wire types are refused.
func (r *Reader) Next() (Field, error) {
	tag, err := r.varint()
	if err != nil {
		return Field{}, err
	}
	num := tag >> 3
	if num == 0 || num > MaxFieldNumber {
		return Field{}, ErrBadTag
	}
	f := Field{Num: uint32(num), Type: WireType(tag & 7)}
	switch f.Type {
	case WireVarint:
		f.Varint, err = r.varint()
		return f, err
	case WireFixed32:
		if len(r.b) < 4 {
			return Field{}, ErrTruncated
		}
		f.Varint = uint64(binary.LittleEndian.Uint32(r.b))
		r.b = r.b[4:]
		return f, nil
	case WireFixed64:
		if len(r.b) < 8 {
			return Field{}, ErrTruncated
		}
		f.Varint = binary.LittleEndian.Uint64(r.b)
		r.b = r.b[8:]
		return f, nil
	case WireBytes:
		n, err := r.varint()
		if err != nil {
			return Field{}, err
		}
		if n > uint64(r.maxLen) {
			return Field{}, ErrFieldTooLong
		}
		if n > uint64(len(r.b)) {
			return Field{}, ErrTruncated
		}
		f.Bytes = r.b[:n]
		r.b = r.b[n:]
		return f, nil
	}
	return Field{}, ErrWireType
}

// decode calls h for every field of b. Fields h ignores are skipped.
func decode(b []byte, h func(Field) error) error {
	if len(b) > MaxPayload {
		return ErrFieldTooLong
	}
	r := NewReader(b, MaxPayload)
	for !r.Done() {
		f, err := r.Next()
		if err != nil {
			return err
		}
		if err := h(f); err != nil {
			return err
		}
	}
	return nil
}
