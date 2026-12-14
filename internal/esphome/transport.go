package esphome

import (
	"bufio"
	"errors"
	"io"

	"simplenvr/internal/esphome/noise"
	"simplenvr/internal/esphome/proto"
)

const (
	// indicatorNoise is the first byte of every encrypted frame (and of the frames of
	// the handshake).
	indicatorNoise = 0x01
	// maxNoiseFrame is the largest encrypted frame: its length field has 16 bits.
	maxNoiseFrame = 0xFFFF
	// maxNoiseRead is the largest encrypted frame the server reads after the handshake.
	// Every message a client sends is small.
	maxNoiseRead = 16 * 1024
	// noiseMaxPayload is the largest message payload in an encrypted frame: the frame
	// holds the tag and a 4-byte header (type and length, 16 bits each).
	noiseMaxPayload = maxNoiseFrame - noise.Overhead - 4
)

var errBadNoiseFrame = errors.New("esphome: malformed encrypted frame")

// transport turns messages into frames and back. A session has one, chosen by the
// first byte the client sends.
type transport interface {
	// readFrame reads one frame. It returns io.EOF only at a frame boundary.
	readFrame() (msgType uint32, payload []byte, err error)
	// appendFrame appends one frame. For an encrypted transport this uses the next
	// nonce, so it must be called in the order the frames are written, by one
	// goroutine at a time.
	appendFrame(dst []byte, msgType uint32, payload []byte) ([]byte, error)
}

type plainTransport struct{ br *bufio.Reader }

func (t plainTransport) readFrame() (uint32, []byte, error) { return proto.ReadFrame(t.br) }

func (plainTransport) appendFrame(dst []byte, msgType uint32, payload []byte) ([]byte, error) {
	return proto.AppendFrame(dst, msgType, payload)
}

// noiseFrame wraps a payload in an encrypted-protocol frame: the indicator and a
// 16-bit length.
func noiseFrame(payload []byte) []byte {
	out := make([]byte, 0, 3+len(payload))
	out = append(out, indicatorNoise, byte(len(payload)>>8), byte(len(payload)))
	return append(out, payload...)
}

// readNoiseFrame reads one frame of the encrypted protocol and returns its payload.
// A frame longer than max is refused before its payload is read.
func readNoiseFrame(br *bufio.Reader, max int) ([]byte, error) {
	var hdr [3]byte
	if _, err := io.ReadFull(br, hdr[:]); err != nil {
		if errors.Is(err, io.ErrUnexpectedEOF) {
			return nil, proto.ErrTruncated
		}
		return nil, err
	}
	if hdr[0] != indicatorNoise {
		return nil, proto.ErrBadIndicator
	}
	n := int(hdr[1])<<8 | int(hdr[2])
	if n > max {
		return nil, proto.ErrFrameTooLarge
	}
	buf := make([]byte, n)
	if _, err := io.ReadFull(br, buf); err != nil {
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			return nil, proto.ErrTruncated
		}
		return nil, err
	}
	return buf, nil
}

// noiseTransport carries messages as encrypted frames. Inside each frame, once
// decrypted, are the message type (16 bits), the payload length (16 bits) and the
// payload; the length must match exactly.
type noiseTransport struct {
	br   *bufio.Reader
	recv *noise.Cipher
	send *noise.Cipher
}

func (t *noiseTransport) readFrame() (uint32, []byte, error) {
	ct, err := readNoiseFrame(t.br, maxNoiseRead)
	if err != nil {
		return 0, nil, err
	}
	pt, err := t.recv.Decrypt(ct)
	if err != nil {
		return 0, nil, err
	}
	if len(pt) < 4 {
		return 0, nil, errBadNoiseFrame
	}
	typ := uint32(pt[0])<<8 | uint32(pt[1])
	n := int(pt[2])<<8 | int(pt[3])
	if n != len(pt)-4 {
		return 0, nil, errBadNoiseFrame
	}
	if n > proto.MaxPayload {
		return 0, nil, proto.ErrFrameTooLarge
	}
	return typ, pt[4:], nil
}

func (t *noiseTransport) appendFrame(dst []byte, msgType uint32, payload []byte) ([]byte, error) {
	// Check everything before the cipher is used, so a refused message never uses a
	// nonce.
	if msgType > proto.MaxMessageType {
		return nil, proto.ErrBadType
	}
	if len(payload) > noiseMaxPayload || len(payload) > proto.MaxPayload {
		return nil, proto.ErrFrameTooLarge
	}
	pt := make([]byte, 0, 4+len(payload))
	pt = append(pt, byte(msgType>>8), byte(msgType), byte(len(payload)>>8), byte(len(payload)))
	pt = append(pt, payload...)
	ct, err := t.send.Encrypt(pt)
	if err != nil {
		return nil, err
	}
	dst = append(dst, indicatorNoise, byte(len(ct)>>8), byte(len(ct)))
	return append(dst, ct...), nil
}
