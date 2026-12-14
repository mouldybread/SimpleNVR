package proto

import (
	"bufio"
	"errors"
	"io"
)

// IndicatorPlaintext is the first byte of every plaintext frame.
const IndicatorPlaintext = 0x00

// MaxMessageType is the largest message type a frame may carry. Encrypted
// frames use 16 bits for the type, so plaintext frames keep to the same range.
const MaxMessageType = 0xFFFF

var (
	ErrBadIndicator  = errors.New("proto: bad frame indicator byte")
	ErrFrameTooLarge = errors.New("proto: frame payload too large")
	ErrBadType       = errors.New("proto: message type out of range")
)

// AppendFrame appends a plaintext frame: 0x00, the payload size as a varint
// (the type is not part of it), the message type as a varint, the payload.
func AppendFrame(dst []byte, msgType uint32, payload []byte) ([]byte, error) {
	if msgType > MaxMessageType {
		return nil, ErrBadType
	}
	if len(payload) > MaxPayload {
		return nil, ErrFrameTooLarge
	}
	dst = append(dst, IndicatorPlaintext)
	dst = AppendVarint(dst, uint64(len(payload)))
	dst = AppendVarint(dst, uint64(msgType))
	return append(dst, payload...), nil
}

func readVarint(br io.ByteReader) (uint64, error) {
	var v uint64
	for i := 0; i < 10; i++ {
		c, err := br.ReadByte()
		if err != nil {
			if err == io.EOF && i > 0 {
				return 0, ErrTruncated
			}
			return 0, err
		}
		if i == 9 && c > 1 {
			return 0, ErrVarintOverflow
		}
		v |= uint64(c&0x7f) << (7 * uint(i))
		if c < 0x80 {
			return v, nil
		}
	}
	return 0, ErrVarintOverflow
}

// ReadFrame reads one plaintext frame. It returns io.EOF only when the stream
// ends before the first byte of a frame; any later end is ErrTruncated. The
// payload size is checked before any payload memory is allocated.
func ReadFrame(br *bufio.Reader) (msgType uint32, payload []byte, err error) {
	ind, err := br.ReadByte()
	if err != nil {
		return 0, nil, err
	}
	if ind != IndicatorPlaintext {
		return 0, nil, ErrBadIndicator
	}
	size, err := readVarint(br)
	if err != nil {
		if err == io.EOF {
			err = ErrTruncated
		}
		return 0, nil, err
	}
	if size > MaxPayload {
		return 0, nil, ErrFrameTooLarge
	}
	typ, err := readVarint(br)
	if err != nil {
		if err == io.EOF {
			err = ErrTruncated
		}
		return 0, nil, err
	}
	if typ > MaxMessageType {
		return 0, nil, ErrBadType
	}
	payload = make([]byte, size)
	if _, err := io.ReadFull(br, payload); err != nil {
		if err == io.EOF || err == io.ErrUnexpectedEOF {
			err = ErrTruncated
		}
		return 0, nil, err
	}
	return uint32(typ), payload, nil
}
