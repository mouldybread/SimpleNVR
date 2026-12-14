package esphome

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"sync"
	"time"

	"simplenvr/internal/esphome/noise"
	"simplenvr/internal/esphome/proto"
)

// commandTimeout is how long a switch command may take.
const commandTimeout = 30 * time.Second

// session is one client connection. The goroutine that reads is the only one that
// answers requests; after SubscribeStates one more goroutine pushes changes. Both
// write through send, which takes wmu.
type session struct {
	s  *Server
	c  net.Conn
	tr transport // chosen before the first message; read by the pusher only after that

	wmu sync.Mutex

	mu       sync.Mutex
	entries  []entry
	listedAt time.Time // when entries was last given to this client
	sent     map[uint32]sentState
	initial  bool
	pushing  bool
	limit    rateLimiter

	wake chan struct{}
	done chan struct{}
	wg   sync.WaitGroup
}

// serve runs one connection until it ends. Before the first HelloRequest a client
// can do nothing and is closed after HelloTimeout. After it, unknown message types
// are ignored, as an ESPHome device does, and every known message must decode or
// the connection is closed.
func (s *Server) serve(c net.Conn) {
	ss := &session{
		s: s, c: c,
		sent:  make(map[uint32]sentState),
		limit: rateLimiter{max: maxStatesPerSecond},
		wake:  make(chan struct{}, 1),
		done:  make(chan struct{}),
	}
	defer func() {
		c.Close()
		close(ss.done)
		ss.wg.Wait()
	}()
	ss.run()
}

// send writes messages as frames. Each is encrypted and written while the write lock
// is held, so the order of nonces is the order on the wire.
func (ss *session) send(msgs ...proto.Message) error {
	type item struct {
		id   uint32
		body []byte
	}
	items := make([]item, 0, len(msgs))
	for _, m := range msgs {
		body, err := m.Marshal()
		if err != nil {
			return err
		}
		items = append(items, item{m.ID(), body})
	}
	ss.wmu.Lock()
	defer ss.wmu.Unlock()
	var buf []byte
	for _, it := range items {
		var err error
		buf, err = ss.tr.appendFrame(buf, it.id, it.body)
		if err != nil {
			return err
		}
	}
	_ = ss.c.SetWriteDeadline(time.Now().Add(ss.s.cfg.WriteTimeout))
	_, err := ss.c.Write(buf)
	return err
}

// chooseTransport looks at the first byte the client sends. 0x00 is a plaintext
// client (served only when plaintext is allowed) and 0x01 an encrypted one (served
// only when there is a key). When there is a key, a client that is not served, a
// plaintext one or one that starts with any other byte (an HTTP request, say), is told
// "Bad indicator byte" and closed, as an ESPHome device with a key does. With no key
// such a client is closed without an answer.
func (ss *session) chooseTransport(br *bufio.Reader) bool {
	s := ss.s
	first, err := br.Peek(1)
	if err != nil {
		return false
	}
	if first[0] == proto.IndicatorPlaintext && s.cfg.AllowPlaintext {
		ss.tr = plainTransport{br}
		return true
	}
	if first[0] == indicatorNoise && s.hasKey() {
		tr, err := ss.noiseHandshake(br)
		if err != nil {
			var ne net.Error
			switch {
			case errors.Is(err, noise.ErrHandshake):
				s.logf("ESPHome API: the encrypted handshake with %s failed; is the key wrong?", ss.c.RemoteAddr())
			case errors.Is(err, errNoKey):
				s.logf("ESPHome API: refused %s: there is no usable key", ss.c.RemoteAddr())
			case errors.Is(err, io.EOF), errors.Is(err, net.ErrClosed), errors.As(err, &ne) && ne.Timeout():
			default:
				s.logf("ESPHome API: the encrypted handshake with %s failed: %v", ss.c.RemoteAddr(), err)
			}
			return false
		}
		ss.tr = tr
		return true
	}
	if s.hasKey() {
		s.logf("ESPHome API: refused a connection from %s that does not use encryption", ss.c.RemoteAddr())
		ss.reject(rejectBadIndicator)
	}
	return false
}

func (ss *session) run() {
	s, c := ss.s, ss.c
	br := bufio.NewReader(c)
	helloDone := false
	_ = c.SetReadDeadline(time.Now().Add(s.cfg.HelloTimeout))
	if !ss.chooseTransport(br) {
		return
	}
	for {
		if helloDone {
			_ = c.SetReadDeadline(time.Now().Add(s.cfg.IdleTimeout))
		}
		typ, payload, err := ss.tr.readFrame()
		if err != nil {
			var ne net.Error
			if !errors.Is(err, io.EOF) && !errors.Is(err, net.ErrClosed) && !(errors.As(err, &ne) && ne.Timeout()) {
				s.logf("ESPHome API: closing %s: %v", c.RemoteAddr(), err)
			}
			return
		}
		msg := proto.New(typ)
		if msg == nil {
			if !helloDone {
				return
			}
			continue
		}
		if err := msg.Unmarshal(payload); err != nil {
			s.logf("ESPHome API: closing %s: bad message %d: %v", c.RemoteAddr(), typ, err)
			return
		}
		if !helloDone {
			req, ok := msg.(*proto.HelloRequest)
			if !ok {
				return
			}
			helloDone = true
			s.logf("ESPHome API: client %s connected (%q, API %d.%d)", c.RemoteAddr(), req.ClientInfo, req.APIVersionMajor, req.APIVersionMinor)
			resp := &proto.HelloResponse{
				APIVersionMajor: APIVersionMajor,
				APIVersionMinor: APIVersionMinor,
				ServerInfo:      ESPHomeVersion + " (SimpleNVR)",
				Name:            s.cfg.Identity.Name,
			}
			if err := ss.send(resp); err != nil {
				return
			}
			continue
		}
		var sendErr error
		switch m := msg.(type) {
		case *proto.PingRequest:
			sendErr = ss.send(&proto.PingResponse{})
		case *proto.DisconnectRequest:
			_ = ss.send(&proto.DisconnectResponse{})
			return
		case *proto.DisconnectResponse:
			return
		case *proto.DeviceInfoRequest:
			sendErr = ss.send(s.deviceInfo())
		case *proto.ListEntitiesRequest:
			sendErr = ss.listEntities()
		case *proto.SubscribeStatesRequest:
			ss.subscribe()
		case *proto.SwitchCommandRequest:
			sendErr = ss.command(m)
		case *proto.DeviceCapabilitiesRequest:
			sendErr = ss.send(&proto.DeviceCapabilitiesResponse{})
		}
		if sendErr != nil {
			return
		}
	}
}

// ensureEntries reads the entity list from the backend if this client has not been
// given one yet. It never calls the backend while holding ss.mu.
func (ss *session) ensureEntries() {
	b := ss.s.cfg.Backend
	if b == nil {
		return
	}
	ss.mu.Lock()
	have := ss.entries != nil
	ss.mu.Unlock()
	if have {
		return
	}
	built := buildEntries(b.Entities())
	ss.mu.Lock()
	if ss.entries == nil {
		ss.entries = built
		ss.listedAt = time.Now()
	}
	ss.mu.Unlock()
}

func (ss *session) listEntities() error {
	var entries []entry
	if b := ss.s.cfg.Backend; b != nil {
		entries = buildEntries(b.Entities())
	}
	ss.mu.Lock()
	if entries != nil {
		ss.entries = entries
		ss.listedAt = time.Now()
	}
	ss.sent = make(map[uint32]sentState)
	ss.initial = ss.pushing
	ss.mu.Unlock()
	msgs := make([]proto.Message, 0, len(entries)+1)
	for _, en := range entries {
		msgs = append(msgs, en.listMessage())
	}
	msgs = append(msgs, &proto.ListEntitiesDoneResponse{})
	return ss.send(msgs...)
}

// subscribe starts pushing states: all of them at once, then changes.
func (ss *session) subscribe() {
	if ss.s.cfg.Backend == nil {
		return
	}
	ss.ensureEntries()
	ss.mu.Lock()
	ss.initial = true
	start := !ss.pushing
	ss.pushing = true
	ss.mu.Unlock()
	if start {
		ss.wg.Add(1)
		go ss.pushLoop()
		return
	}
	select {
	case ss.wake <- struct{}{}:
	default:
	}
}

func (ss *session) pushLoop() {
	defer ss.wg.Done()
	t := time.NewTicker(ss.s.cfg.PollInterval)
	defer t.Stop()
	ss.pushOnce()
	for {
		select {
		case <-ss.done:
			return
		case <-t.C:
		case <-ss.wake:
		}
		ss.pushOnce()
	}
}

// pushOnce sends the states that changed, then checks whether the entity list did.
// States go first so a change that came with the list change is not lost.
func (ss *session) pushOnce() {
	ss.pushStates()
	ss.closeIfListChanged()
}

// closeIfListChanged asks the client to reconnect when the backend's entity list is
// no longer the one this client was given. The protocol has no "list changed"
// message; a client that reconnects reads the list again. The close waits until the
// client's list is ListChangeInterval old, so one client is closed at most once in
// each interval. A client that has not subscribed is never closed here.
func (ss *session) closeIfListChanged() {
	b := ss.s.cfg.Backend
	if b == nil {
		return
	}
	built := buildEntries(b.Entities())
	ss.mu.Lock()
	due := ss.entries != nil && !entriesEqual(ss.entries, built) &&
		listChangeDue(ss.listedAt, time.Now(), ss.s.cfg.ListChangeInterval)
	ss.mu.Unlock()
	if !due {
		return
	}
	ss.s.logf("ESPHome API: the entity list changed; closing %s so the client reads it again", ss.c.RemoteAddr())
	_ = ss.send(&proto.DisconnectRequest{})
	ss.c.Close()
}

type sentUpdate struct {
	key uint32
	st  sentState
}

// pushStates sends every state that changed. The first push after a subscribe sends
// all states and is not rate limited; later pushes send at most maxStatesPerSecond
// messages a second and keep the rest for the next poll.
func (ss *session) pushStates() {
	b := ss.s.cfg.Backend
	if b == nil {
		return
	}
	states := b.States()
	now := time.Now()

	ss.mu.Lock()
	initial := ss.initial
	ss.initial = false
	if initial {
		ss.sent = make(map[uint32]sentState)
	}
	var out []proto.Message
	var updates []sentUpdate
	for _, en := range ss.entries {
		cur := normalizeState(en.Entity, states[en.ObjectID])
		last, had := ss.sent[en.Key]
		if !initial {
			if !shouldSend(en.Entity, last, had, cur, now) {
				continue
			}
			if !ss.limit.take(now) {
				break
			}
		}
		msg := stateMessage(en, cur)
		if msg == nil {
			continue
		}
		out = append(out, msg)
		updates = append(updates, sentUpdate{en.Key, sentState{State: cur, at: now}})
	}
	ss.mu.Unlock()

	if len(out) == 0 {
		return
	}
	if err := ss.send(out...); err != nil {
		ss.c.Close()
		return
	}
	ss.mu.Lock()
	for _, u := range updates {
		ss.sent[u.key] = u.st
	}
	ss.mu.Unlock()
}

func (ss *session) findSwitch(key uint32) (entry, bool) {
	ss.mu.Lock()
	defer ss.mu.Unlock()
	for _, en := range ss.entries {
		if en.Key == key && en.Kind == KindSwitch {
			return en, true
		}
	}
	return entry{}, false
}

// sendState sends the real current state of one entity to this client.
func (ss *session) sendState(en entry) error {
	st := normalizeState(en.Entity, ss.s.cfg.Backend.States()[en.ObjectID])
	msg := stateMessage(en, st)
	if msg == nil {
		return nil
	}
	if err := ss.send(msg); err != nil {
		return err
	}
	ss.mu.Lock()
	ss.sent[en.Key] = sentState{State: st, at: time.Now()}
	ss.mu.Unlock()
	return nil
}

// command turns a switch on or off. A command for an unknown key or for something
// that is not a switch is ignored. A command while another one for the same switch
// runs, or inside the cooldown, is ignored and the current state is sent again.
// What is sent after a command is the real state, not the command.
func (ss *session) command(m *proto.SwitchCommandRequest) error {
	b := ss.s.cfg.Backend
	if b == nil {
		return nil
	}
	ss.ensureEntries()
	en, ok := ss.findSwitch(m.Key)
	if !ok {
		return nil
	}
	if !ss.s.cmds.begin(en.ObjectID, time.Now()) {
		return ss.sendState(en)
	}
	base := ss.s.ctx
	if base == nil {
		base = context.Background()
	}
	ctx, cancel := context.WithTimeout(base, commandTimeout)
	err := b.SetSwitch(ctx, en.ObjectID, m.State)
	cancel()
	ss.s.cmds.end(en.ObjectID, time.Now())
	if err != nil {
		ss.s.logf("ESPHome API: command for %s failed", en.ObjectID)
	}
	return ss.sendState(en)
}
