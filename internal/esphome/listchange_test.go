package esphome

import (
	"testing"
	"time"

	"simplenvr/internal/esphome/proto"
)

func (f *fakeBackend) mutate(change func([]Entity) []Entity) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.entities = change(append([]Entity(nil), f.entities...))
}

func withListChange(fb *fakeBackend, interval time.Duration) func(*Config) {
	return func(c *Config) {
		c.Backend = fb
		c.PollInterval = 20 * time.Millisecond
		c.CommandCooldown = 100 * time.Millisecond
		c.ListChangeInterval = interval
	}
}

func TestEntriesEqual(t *testing.T) {
	a := buildEntries(testEntities())
	b := buildEntries(testEntities())
	if !entriesEqual(a, b) {
		t.Fatal("the same list was reported as different")
	}
	if entriesEqual(a, b[:3]) {
		t.Error("a shorter list was reported as equal")
	}
	renamed := buildEntries(testEntities())
	renamed[0].Name = "Other"
	if entriesEqual(a, renamed) {
		t.Error("a renamed entity was reported as equal")
	}
	swapped := buildEntries(testEntities())
	swapped[0], swapped[1] = swapped[1], swapped[0]
	if entriesEqual(a, swapped) {
		t.Error("a different order was reported as equal")
	}
	if !entriesEqual(nil, []entry{}) {
		t.Error("two empty lists must be equal")
	}
}

func TestListChangeDue(t *testing.T) {
	t0 := time.Unix(1000, 0)
	if listChangeDue(t0, t0.Add(9900*time.Millisecond), 10*time.Second) {
		t.Error("due before the list was old enough")
	}
	if !listChangeDue(t0, t0.Add(10*time.Second), 10*time.Second) {
		t.Error("not due when the list is exactly old enough")
	}
}

func TestListChangeClosesASubscribedClient(t *testing.T) {
	cases := map[string]func([]Entity) []Entity{
		"entity added": func(es []Entity) []Entity {
			return append(es, Entity{ObjectID: "camera_id_b_recording", Name: "B recording", Kind: KindSwitch})
		},
		"entity removed": func(es []Entity) []Entity { return es[:len(es)-1] },
		"entity renamed": func(es []Entity) []Entity { es[0].Name = "Renamed"; return es },
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			fb := newFakeBackend()
			ts := startTestServer(t, withListChange(fb, 100*time.Millisecond))
			cl := ts.dial(t)
			listAndSubscribe(t, cl)
			fb.mutate(change)
			waitFor[*proto.DisconnectRequest](t, cl)
			cl.expectClosed(t)

			// A client that connects again is given the new list.
			want := len(fb.Entities())
			cl2 := ts.dial(t)
			cl2.hello(t)
			cl2.send(t, &proto.ListEntitiesRequest{})
			got := 0
			for {
				if _, done := cl2.recv(t).(*proto.ListEntitiesDoneResponse); done {
					break
				}
				got++
			}
			if got != want {
				t.Fatalf("new connection was given %d entities, want %d", got, want)
			}
		})
	}
}

func TestUnchangedListKeepsASubscribedClient(t *testing.T) {
	ts := startTestServer(t, withListChange(newFakeBackend(), 50*time.Millisecond))
	cl := ts.dial(t)
	listAndSubscribe(t, cl)
	if m, ok := cl.tryRecv(t, 400*time.Millisecond); ok {
		t.Fatalf("an unchanged list produced %T", m)
	}
	cl.send(t, &proto.PingRequest{})
	waitFor[*proto.PingResponse](t, cl)
}

func TestListChangeDoesNotCloseAClientThatDidNotSubscribe(t *testing.T) {
	fb := newFakeBackend()
	ts := startTestServer(t, withListChange(fb, 50*time.Millisecond))
	cl := ts.dial(t)
	cl.hello(t)
	cl.send(t, &proto.ListEntitiesRequest{})
	for i := 0; i < 5; i++ {
		cl.recv(t)
	}
	fb.mutate(func(es []Entity) []Entity { return es[:1] })
	if m, ok := cl.tryRecv(t, 400*time.Millisecond); ok {
		t.Fatalf("a client that did not subscribe was sent %T", m)
	}
	cl.send(t, &proto.PingRequest{})
	waitFor[*proto.PingResponse](t, cl)
}
