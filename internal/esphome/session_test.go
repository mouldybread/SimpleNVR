package esphome

import (
	"context"
	"errors"
	"net"
	"sync"
	"testing"
	"time"

	"simplenvr/internal/esphome/proto"
)

type fakeBackend struct {
	mu       sync.Mutex
	entities []Entity
	states   map[string]State
	calls    []bool
	setErr   error
}

func newFakeBackend() *fakeBackend {
	return &fakeBackend{entities: testEntities(), states: testStates()}
}

func testEntities() []Entity {
	return []Entity{
		{ObjectID: "disk_used", Name: "Disk used", Kind: KindSensor, Unit: "%", AccuracyDecimals: 1, MeasurementClass: true},
		{ObjectID: "started_at", Name: "Started at", Kind: KindTextSensor, DeviceClass: "timestamp"},
		{ObjectID: "camera_id_a_problem", Name: "Recording problem", Kind: KindBinarySensor, DeviceClass: "problem"},
		{ObjectID: "camera_id_a_recording", Name: "Recording", Kind: KindSwitch},
	}
}

func testStates() map[string]State {
	return map[string]State{
		"disk_used":             {Known: true, Number: 42.5},
		"started_at":            {Known: true, Text: "2026-12-15T00:00:00+00:00"},
		"camera_id_a_problem":   {Known: true, On: false},
		"camera_id_a_recording": {Known: true, On: false},
	}
}

func (f *fakeBackend) Entities() []Entity {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]Entity(nil), f.entities...)
}

func (f *fakeBackend) States() map[string]State {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make(map[string]State, len(f.states))
	for k, v := range f.states {
		out[k] = v
	}
	return out
}

func (f *fakeBackend) SetSwitch(_ context.Context, id string, on bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, on)
	if f.setErr != nil {
		return f.setErr
	}
	f.states[id] = State{Known: true, On: on}
	return nil
}

func (f *fakeBackend) set(id string, st State) {
	f.mu.Lock()
	f.states[id] = st
	f.mu.Unlock()
}

func (f *fakeBackend) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

func withBackend(fb *fakeBackend, cooldown time.Duration) func(*Config) {
	return func(c *Config) {
		c.Backend = fb
		c.PollInterval = 20 * time.Millisecond
		c.CommandCooldown = cooldown
	}
}

func (cl *testClient) tryRecv(t *testing.T, d time.Duration) (proto.Message, bool) {
	t.Helper()
	_ = cl.c.SetReadDeadline(time.Now().Add(d))
	typ, payload, err := proto.ReadFrame(cl.br)
	if err != nil {
		var ne net.Error
		if errors.As(err, &ne) && ne.Timeout() {
			return nil, false
		}
		t.Fatalf("read: %v", err)
	}
	m := proto.New(typ)
	if m == nil {
		t.Fatalf("unknown message type %d", typ)
	}
	if err := m.Unmarshal(payload); err != nil {
		t.Fatalf("message %d: %v", typ, err)
	}
	return m, true
}

func waitFor[T proto.Message](t *testing.T, cl *testClient) T {
	t.Helper()
	for i := 0; i < 50; i++ {
		if m, ok := cl.recv(t).(T); ok {
			return m
		}
	}
	var zero T
	t.Fatalf("no %T received", zero)
	return zero
}

// listAndSubscribe does the handshake, lists the entities and subscribes, and
// returns the four state messages of the initial push.
func listAndSubscribe(t *testing.T, cl *testClient) []proto.Message {
	t.Helper()
	cl.hello(t)
	cl.send(t, &proto.ListEntitiesRequest{})
	for i := 0; i < 4; i++ {
		cl.recv(t)
	}
	if _, ok := cl.recv(t).(*proto.ListEntitiesDoneResponse); !ok {
		t.Fatal("expected ListEntitiesDoneResponse")
	}
	cl.send(t, &proto.SubscribeStatesRequest{})
	var states []proto.Message
	for i := 0; i < 4; i++ {
		states = append(states, cl.recv(t))
	}
	return states
}

func TestListEntities(t *testing.T) {
	ts := startTestServer(t, withBackend(newFakeBackend(), time.Second))
	cl := ts.dial(t)
	cl.hello(t)
	cl.send(t, &proto.ListEntitiesRequest{})

	sensor, ok := cl.recv(t).(*proto.ListEntitiesSensorResponse)
	if !ok || sensor.ObjectID != "disk_used" || sensor.Key != Key("disk_used") || sensor.Name != "Disk used" ||
		sensor.UnitOfMeasurement != "%" || sensor.AccuracyDecimals != 1 || sensor.StateClass != proto.StateClassMeasurement {
		t.Fatalf("sensor = %+v", sensor)
	}
	text, ok := cl.recv(t).(*proto.ListEntitiesTextSensorResponse)
	if !ok || text.ObjectID != "started_at" || text.Key != Key("started_at") || text.DeviceClass != "timestamp" {
		t.Fatalf("text sensor = %+v", text)
	}
	binary, ok := cl.recv(t).(*proto.ListEntitiesBinarySensorResponse)
	if !ok || binary.ObjectID != "camera_id_a_problem" || binary.DeviceClass != "problem" {
		t.Fatalf("binary sensor = %+v", binary)
	}
	sw, ok := cl.recv(t).(*proto.ListEntitiesSwitchResponse)
	if !ok || sw.ObjectID != "camera_id_a_recording" || sw.Key != Key("camera_id_a_recording") || sw.Name != "Recording" {
		t.Fatalf("switch = %+v", sw)
	}
	if _, ok := cl.recv(t).(*proto.ListEntitiesDoneResponse); !ok {
		t.Fatal("expected ListEntitiesDoneResponse")
	}
}

func TestSubscribePushesEveryStateThenOnlyChanges(t *testing.T) {
	fb := newFakeBackend()
	ts := startTestServer(t, withBackend(fb, time.Second))
	cl := ts.dial(t)
	states := listAndSubscribe(t, cl)

	if m, ok := states[0].(*proto.SensorStateResponse); !ok || m.Key != Key("disk_used") || m.State != 42.5 || m.MissingState {
		t.Fatalf("sensor state = %+v", states[0])
	}
	if m, ok := states[1].(*proto.TextSensorStateResponse); !ok || m.Key != Key("started_at") || m.State != "2026-12-15T00:00:00+00:00" || m.MissingState {
		t.Fatalf("text state = %+v", states[1])
	}
	if m, ok := states[2].(*proto.BinarySensorStateResponse); !ok || m.Key != Key("camera_id_a_problem") || m.State || m.MissingState {
		t.Fatalf("binary state = %+v", states[2])
	}
	if m, ok := states[3].(*proto.SwitchStateResponse); !ok || m.Key != Key("camera_id_a_recording") || m.State {
		t.Fatalf("switch state = %+v", states[3])
	}

	if m, ok := cl.tryRecv(t, 250*time.Millisecond); ok {
		t.Fatalf("a state was pushed without a change: %+v", m)
	}

	fb.set("disk_used", State{Known: true, Number: 43})
	if m := waitFor[*proto.SensorStateResponse](t, cl); m.State != 43 || m.Key != Key("disk_used") {
		t.Fatalf("changed sensor state = %+v", m)
	}

	fb.set("disk_used", State{})
	if m := waitFor[*proto.SensorStateResponse](t, cl); !m.MissingState {
		t.Fatalf("unknown sensor state = %+v", m)
	}
}

func TestSwitchCommandReportsTheRealState(t *testing.T) {
	fb := newFakeBackend()
	ts := startTestServer(t, withBackend(fb, 400*time.Millisecond))
	cl := ts.dial(t)
	listAndSubscribe(t, cl)
	key := Key("camera_id_a_recording")

	cl.send(t, &proto.SwitchCommandRequest{Key: key, State: true})
	if m := waitFor[*proto.SwitchStateResponse](t, cl); !m.State || m.Key != key {
		t.Fatalf("state after on = %+v", m)
	}
	if fb.callCount() != 1 {
		t.Fatalf("backend called %d times", fb.callCount())
	}

	// Inside the cooldown the command is ignored and the state is sent again.
	cl.send(t, &proto.SwitchCommandRequest{Key: key, State: false})
	if m := waitFor[*proto.SwitchStateResponse](t, cl); !m.State {
		t.Fatalf("state during cooldown = %+v", m)
	}
	if fb.callCount() != 1 {
		t.Fatalf("a command ran inside the cooldown: %d calls", fb.callCount())
	}

	time.Sleep(500 * time.Millisecond)
	cl.send(t, &proto.SwitchCommandRequest{Key: key, State: false})
	for i := 0; ; i++ {
		if m := waitFor[*proto.SwitchStateResponse](t, cl); !m.State {
			break
		}
		if i > 20 {
			t.Fatal("switch never reported off")
		}
	}
	if fb.callCount() != 2 {
		t.Fatalf("backend called %d times, want 2", fb.callCount())
	}
}

func TestFailedSwitchCommandKeepsTheOldState(t *testing.T) {
	fb := newFakeBackend()
	fb.setErr = errors.New("storage is not available")
	ts := startTestServer(t, withBackend(fb, 100*time.Millisecond))
	cl := ts.dial(t)
	listAndSubscribe(t, cl)

	cl.send(t, &proto.SwitchCommandRequest{Key: Key("camera_id_a_recording"), State: true})
	if m := waitFor[*proto.SwitchStateResponse](t, cl); m.State {
		t.Fatalf("state after a failed command = %+v", m)
	}
	if fb.callCount() != 1 {
		t.Fatalf("backend called %d times", fb.callCount())
	}
}

func TestCommandForANonSwitchOrUnknownKeyIsIgnored(t *testing.T) {
	fb := newFakeBackend()
	ts := startTestServer(t, withBackend(fb, 100*time.Millisecond))
	cl := ts.dial(t)
	listAndSubscribe(t, cl)

	cl.send(t, &proto.SwitchCommandRequest{Key: Key("disk_used"), State: true})
	cl.send(t, &proto.SwitchCommandRequest{Key: 12345, State: true})
	cl.send(t, &proto.PingRequest{})
	waitFor[*proto.PingResponse](t, cl)
	if fb.callCount() != 0 {
		t.Fatalf("backend was called %d times", fb.callCount())
	}
}

func TestCommandWithoutListingFirst(t *testing.T) {
	fb := newFakeBackend()
	ts := startTestServer(t, withBackend(fb, 100*time.Millisecond))
	cl := ts.dial(t)
	cl.hello(t)
	cl.send(t, &proto.SwitchCommandRequest{Key: Key("camera_id_a_recording"), State: true})
	if m := waitFor[*proto.SwitchStateResponse](t, cl); !m.State {
		t.Fatalf("state = %+v", m)
	}
}

func TestSecondSubscribeSendsEverythingAgain(t *testing.T) {
	ts := startTestServer(t, withBackend(newFakeBackend(), time.Second))
	cl := ts.dial(t)
	listAndSubscribe(t, cl)
	cl.send(t, &proto.SubscribeStatesRequest{})
	for i := 0; i < 4; i++ {
		cl.recv(t)
	}
}

func TestEntityListIsEmptyWithoutABackend(t *testing.T) {
	ts := startTestServer(t, nil)
	cl := ts.dial(t)
	cl.hello(t)
	cl.send(t, &proto.ListEntitiesRequest{})
	if _, ok := cl.recv(t).(*proto.ListEntitiesDoneResponse); !ok {
		t.Fatal("expected only ListEntitiesDoneResponse")
	}
	cl.send(t, &proto.SubscribeStatesRequest{})
	cl.send(t, &proto.PingRequest{})
	if _, ok := cl.recv(t).(*proto.PingResponse); !ok {
		t.Fatal("expected PingResponse")
	}
}

func TestShutdownWithASubscribedClient(t *testing.T) {
	ts := startTestServer(t, withBackend(newFakeBackend(), time.Second))
	cl := ts.dial(t)
	listAndSubscribe(t, cl)
	ts.cancel()
	select {
	case <-ts.done:
	case <-time.After(3 * time.Second):
		t.Fatal("Run did not return after cancel")
	}
	if ts.err != nil {
		t.Fatalf("Run returned %v", ts.err)
	}
	cl.expectClosed(t)
}
