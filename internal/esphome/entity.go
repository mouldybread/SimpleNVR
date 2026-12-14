package esphome

import (
	"math"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"simplenvr/internal/esphome/proto"
)

const (
	// MaxEntities is the most entities one client is told about.
	MaxEntities = 512
	// maxStatesPerSecond limits state messages sent to one client after the first
	// full push when it subscribes.
	maxStatesPerSecond = 10
)

// Key is the key Home Assistant uses for an entity: the 32-bit FNV-1 hash of the
// object id, as ESPHome computes it.
func Key(objectID string) uint32 {
	h := uint32(2166136261)
	for i := 0; i < len(objectID); i++ {
		h *= 16777619
		h ^= uint32(objectID[i])
	}
	return h
}

type entry struct {
	Entity
	Key uint32
}

func validObjectID(s string) bool {
	if len(s) == 0 || len(s) > proto.MaxObjectID {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_') {
			return false
		}
	}
	return true
}

// cleanText removes invalid UTF-8 and control characters and cuts the result to at
// most max bytes at a character boundary.
func cleanText(s string, max int) string {
	s = strings.ToValidUTF8(s, "")
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r < 0xa0) {
			return -1
		}
		return r
	}, s)
	if len(s) <= max {
		return s
	}
	cut := max
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}

// buildEntries checks and cleans the entities a backend lists. Entities with an
// invalid or repeated object id or key, or an unknown kind, are left out, and so
// is everything past MaxEntities.
func buildEntries(es []Entity) []entry {
	seen := make(map[uint32]bool)
	out := make([]entry, 0, len(es))
	for _, e := range es {
		if len(out) >= MaxEntities {
			break
		}
		if !validObjectID(e.ObjectID) || e.Kind < KindSensor || e.Kind > KindSwitch {
			continue
		}
		k := Key(e.ObjectID)
		if k == 0 || seen[k] {
			continue
		}
		seen[k] = true
		e.Name = cleanText(e.Name, proto.MaxEntityName)
		if e.Name == "" {
			e.Name = e.ObjectID
		}
		e.Icon = cleanText(e.Icon, proto.MaxIcon)
		e.DeviceClass = cleanText(e.DeviceClass, proto.MaxDeviceClass)
		e.Unit = cleanText(e.Unit, proto.MaxUnit)
		out = append(out, entry{Entity: e, Key: k})
	}
	return out
}

func (en entry) category() uint32 {
	if en.Diagnostic {
		return proto.EntityCategoryDiagnostic
	}
	return proto.EntityCategoryNone
}

// listMessage is the ListEntities response for the entity.
func (en entry) listMessage() proto.Message {
	switch en.Kind {
	case KindSensor:
		class := uint32(proto.StateClassNone)
		if en.MeasurementClass {
			class = proto.StateClassMeasurement
		}
		return &proto.ListEntitiesSensorResponse{
			ObjectID: en.ObjectID, Key: en.Key, Name: en.Name, Icon: en.Icon,
			UnitOfMeasurement: en.Unit, AccuracyDecimals: en.AccuracyDecimals,
			DeviceClass: en.DeviceClass, StateClass: class,
			DisabledByDefault: en.DisabledByDefault, EntityCategory: en.category(),
		}
	case KindTextSensor:
		return &proto.ListEntitiesTextSensorResponse{
			ObjectID: en.ObjectID, Key: en.Key, Name: en.Name, Icon: en.Icon,
			DeviceClass: en.DeviceClass, DisabledByDefault: en.DisabledByDefault, EntityCategory: en.category(),
		}
	case KindBinarySensor:
		return &proto.ListEntitiesBinarySensorResponse{
			ObjectID: en.ObjectID, Key: en.Key, Name: en.Name, Icon: en.Icon,
			DeviceClass: en.DeviceClass, DisabledByDefault: en.DisabledByDefault, EntityCategory: en.category(),
		}
	}
	return &proto.ListEntitiesSwitchResponse{
		ObjectID: en.ObjectID, Key: en.Key, Name: en.Name, Icon: en.Icon,
		DeviceClass: en.DeviceClass, DisabledByDefault: en.DisabledByDefault, EntityCategory: en.category(),
	}
}

// normalizeState makes a backend value safe to compare and send: an unknown value
// is the zero State, a sensor value that is not a finite number is unknown, and
// text is cleaned.
func normalizeState(e Entity, st State) State {
	if !st.Known {
		return State{}
	}
	switch e.Kind {
	case KindSensor:
		if math.IsNaN(float64(st.Number)) || math.IsInf(float64(st.Number), 0) {
			return State{}
		}
		return State{Known: true, Number: st.Number}
	case KindTextSensor:
		return State{Known: true, Text: cleanText(st.Text, proto.MaxTextState)}
	}
	return State{Known: true, On: st.On}
}

// stateMessage is the state message for a normalized state. It returns nil for a
// switch whose state is unknown: the protocol has no way to say so.
func stateMessage(en entry, st State) proto.Message {
	switch en.Kind {
	case KindSensor:
		return &proto.SensorStateResponse{Key: en.Key, State: st.Number, MissingState: !st.Known}
	case KindTextSensor:
		return &proto.TextSensorStateResponse{Key: en.Key, State: st.Text, MissingState: !st.Known}
	case KindBinarySensor:
		return &proto.BinarySensorStateResponse{Key: en.Key, State: st.On, MissingState: !st.Known}
	case KindSwitch:
		if !st.Known {
			return nil
		}
		return &proto.SwitchStateResponse{Key: en.Key, State: st.On}
	}
	return nil
}

// sentState is what a client was last sent for an entity.
type sentState struct {
	State
	at time.Time
}

// shouldSend decides whether a changed value is pushed now.
func shouldSend(e Entity, last sentState, had bool, cur State, now time.Time) bool {
	if !had {
		return true
	}
	if e.MinInterval > 0 && now.Sub(last.at) < e.MinInterval {
		return false
	}
	if cur.Known != last.Known {
		return true
	}
	if !cur.Known {
		return false
	}
	switch e.Kind {
	case KindSensor:
		if e.Epsilon > 0 {
			return float32(math.Abs(float64(cur.Number-last.Number))) >= e.Epsilon
		}
		return cur.Number != last.Number
	case KindTextSensor:
		return cur.Text != last.Text
	}
	return cur.On != last.On
}

// rateLimiter allows at most max events in each second, counted from the first.
type rateLimiter struct {
	start time.Time
	n     int
	max   int
}

func (r *rateLimiter) take(now time.Time) bool {
	if r.start.IsZero() || now.Sub(r.start) >= time.Second {
		r.start = now
		r.n = 0
	}
	if r.n >= r.max {
		return false
	}
	r.n++
	return true
}

// commandGate lets one command per switch run at a time and ignores commands for a
// while after the last one finished. It is shared by every client.
type commandGate struct {
	mu       sync.Mutex
	cooldown time.Duration
	running  map[string]bool
	last     map[string]time.Time
}

func newCommandGate(cooldown time.Duration) *commandGate {
	return &commandGate{cooldown: cooldown, running: make(map[string]bool), last: make(map[string]time.Time)}
}

func (g *commandGate) begin(id string, now time.Time) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.running[id] {
		return false
	}
	if t, ok := g.last[id]; ok && now.Sub(t) < g.cooldown {
		return false
	}
	g.running[id] = true
	return true
}

func (g *commandGate) end(id string, now time.Time) {
	g.mu.Lock()
	delete(g.running, id)
	g.last[id] = now
	g.mu.Unlock()
}
