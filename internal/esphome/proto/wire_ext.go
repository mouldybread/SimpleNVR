package proto

import (
	"encoding/binary"
	"math"
)

// Fixed32 writes a 32-bit little-endian field unless v is zero.
func (w *Writer) Fixed32(field, v uint32) {
	if w.err != nil || v == 0 {
		return
	}
	if w.tag(field, WireFixed32) {
		w.buf = binary.LittleEndian.AppendUint32(w.buf, v)
	}
}

// Float32 writes a float field unless it is +0.
func (w *Writer) Float32(field uint32, v float32) {
	w.Fixed32(field, math.Float32bits(v))
}

// Fixed32 returns a 32-bit fixed-width field.
func (f Field) Fixed32() (uint32, error) {
	if f.Type != WireFixed32 {
		return 0, ErrWireType
	}
	return uint32(f.Varint), nil
}

// Float32 returns a 32-bit fixed-width field as a float.
func (f Field) Float32() (float32, error) {
	u, err := f.Fixed32()
	if err != nil {
		return 0, err
	}
	return math.Float32frombits(u), nil
}
