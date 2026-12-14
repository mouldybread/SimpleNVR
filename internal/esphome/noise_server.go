package esphome

import (
	"bufio"
	"errors"
	"time"

	"simplenvr/internal/esphome/noise"
)

// handshakeMACFailure is the text ESPHome devices send when the key is wrong. Clients
// compare it exactly to tell a wrong key from other failures.
const handshakeMACFailure = "Handshake MAC failure"

// maxNoiseHello is the most a client's hello frame may carry. It is empty in practice.
const maxNoiseHello = 64

var errBadHandshakeFrame = errors.New("esphome: malformed handshake frame")

// writeRaw writes bytes that are already framed, under the write lock.
func (ss *session) writeRaw(b []byte) error {
	ss.wmu.Lock()
	defer ss.wmu.Unlock()
	_ = ss.c.SetWriteDeadline(time.Now().Add(ss.s.cfg.WriteTimeout))
	_, err := ss.c.Write(b)
	return err
}

// noiseHandshake is the server side of the encrypted handshake.
//
//  1. The client sends a hello frame (empty) and, usually in the same write, its
//     handshake frame: 0x00 and the 48-byte first Noise message.
//  2. The server answers with its hello: 0x01 (the protocol it chose), its name, a
//     zero byte, its MAC address and a zero byte.
//  3. The server answers the handshake frame with 0x00 and the 48-byte second
//     message, or, if the key is wrong, with 0x01 and the text "Handshake MAC
//     failure", and closes.
//
// The whole exchange has to finish within the hello timeout.
func (ss *session) noiseHandshake(br *bufio.Reader) (transport, error) {
	if _, err := readNoiseFrame(br, maxNoiseHello); err != nil {
		return nil, err
	}
	id := ss.s.cfg.Identity
	hello := []byte{0x01}
	hello = append(hello, id.Name...)
	hello = append(hello, 0)
	hello = append(hello, id.MAC...)
	hello = append(hello, 0)
	if err := ss.writeRaw(noiseFrame(hello)); err != nil {
		return nil, err
	}

	frame, err := readNoiseFrame(br, 1+noise.Message1Size)
	if err != nil {
		return nil, err
	}
	if len(frame) != 1+noise.Message1Size || frame[0] != 0x00 {
		return nil, errBadHandshakeFrame
	}
	resp, err := noise.NewResponder(ss.s.cfg.Key)
	if err != nil {
		return nil, err
	}
	if err := resp.ReadMessage1(frame[1:]); err != nil {
		_ = ss.writeRaw(noiseFrame(append([]byte{0x01}, handshakeMACFailure...)))
		return nil, err
	}
	msg2, err := resp.WriteMessage2()
	if err != nil {
		return nil, err
	}
	if err := ss.writeRaw(noiseFrame(append([]byte{0x00}, msg2...))); err != nil {
		return nil, err
	}
	recv, send, err := resp.Split()
	if err != nil {
		return nil, err
	}
	return &noiseTransport{br: br, recv: recv, send: send}, nil
}
