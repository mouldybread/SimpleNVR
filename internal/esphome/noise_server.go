package esphome

import (
	"bufio"
	"errors"
	"strings"
	"time"

	"simplenvr/internal/esphome/noise"
	"simplenvr/internal/esphome/proto"
)

// The texts of the reject frame, as ESPHome's APINoiseFrameHelper sends them. A client
// compares the first one exactly to tell a wrong key from other failures.
const (
	handshakeMACFailure = "Handshake MAC failure"
	rejectHandshake     = "Handshake error"
	rejectBadIndicator  = "Bad indicator byte"
	rejectBadLen        = "Bad handshake packet len"
	rejectEmpty         = "Empty handshake message"
	rejectBadStatus     = "Bad handshake error byte"
)

// maxHandshakeFrame is the most the hello frame and the handshake frame may carry
// (ESPHome's MAX_HANDSHAKE_SIZE).
const maxHandshakeFrame = 128

var (
	errBadHandshakeFrame = errors.New("esphome: malformed handshake frame")
	errNoKey             = errors.New("esphome: there is no usable key")
)

// rejectFrame is a frame that tells a client why it was refused: the status byte 0x01
// and a text.
func rejectFrame(text string) []byte {
	return noiseFrame(append([]byte{0x01}, text...))
}

// hexMAC is the MAC address as the server hello and the mDNS record carry it: twelve
// lowercase hex digits and no colons.
func hexMAC(mac string) string {
	return strings.ToLower(strings.ReplaceAll(mac, ":", ""))
}

// writeRaw writes bytes that are already framed, under the write lock.
func (ss *session) writeRaw(b []byte) error {
	ss.wmu.Lock()
	defer ss.wmu.Unlock()
	_ = ss.c.SetWriteDeadline(time.Now().Add(ss.s.cfg.WriteTimeout))
	_, err := ss.c.Write(b)
	return err
}

func (ss *session) reject(text string) { _ = ss.writeRaw(rejectFrame(text)) }

// rejectFraming answers a framing error of the handshake with the matching text. An
// end of the stream or a timeout gets no answer.
func (ss *session) rejectFraming(err error) {
	switch {
	case errors.Is(err, proto.ErrBadIndicator):
		ss.reject(rejectBadIndicator)
	case errors.Is(err, proto.ErrFrameTooLarge):
		ss.reject(rejectBadLen)
	}
}

// noiseHandshake is the server side of the encrypted handshake.
//
//  1. The client sends a hello frame (empty for aioesphomeapi). The prologue of the
//     handshake is made from it.
//  2. The server answers with its hello: 0x01 (the protocol it chose), its name, a
//     zero byte, its MAC address as twelve lowercase hex digits and a zero byte.
//  3. The client sends the handshake frame: 0x00 and the 48-byte first message.
//  4. The server answers with 0x00 and the 48-byte second message. If something is
//     wrong it answers with 0x01 and a text (see the reject texts) and closes.
//
// The key is asked for at the start of each handshake and wiped when it is done. The
// whole exchange has to finish within the hello timeout.
func (ss *session) noiseHandshake(br *bufio.Reader) (transport, error) {
	hello, err := readNoiseFrame(br, maxHandshakeFrame)
	if err != nil {
		ss.rejectFraming(err)
		return nil, err
	}
	key, err := ss.s.handshakeKey()
	if err != nil {
		return nil, err
	}
	defer clear(key)
	resp, err := noise.NewResponderForHello(key, hello)
	if err != nil {
		return nil, err
	}

	id := ss.s.cfg.Identity
	srvHello := []byte{0x01}
	srvHello = append(srvHello, id.Name...)
	srvHello = append(srvHello, 0)
	srvHello = append(srvHello, hexMAC(id.MAC)...)
	srvHello = append(srvHello, 0)
	if err := ss.writeRaw(noiseFrame(srvHello)); err != nil {
		return nil, err
	}

	frame, err := readNoiseFrame(br, maxHandshakeFrame)
	if err != nil {
		ss.rejectFraming(err)
		return nil, err
	}
	switch {
	case len(frame) == 0:
		ss.reject(rejectEmpty)
		return nil, errBadHandshakeFrame
	case frame[0] != 0x00:
		ss.reject(rejectBadStatus)
		return nil, errBadHandshakeFrame
	case len(frame) != 1+noise.Message1Size:
		ss.reject(rejectHandshake)
		return nil, errBadHandshakeFrame
	}
	if err := resp.ReadMessage1(frame[1:]); err != nil {
		ss.reject(handshakeMACFailure)
		return nil, err
	}
	msg2, err := resp.WriteMessage2()
	if err != nil {
		ss.reject(rejectHandshake)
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
