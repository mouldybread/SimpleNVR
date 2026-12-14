package esphome

import (
	"fmt"
	"math"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"simplenvr/internal/esphome/proto"
)

func TestKeyIsFNV1(t *testing.T) {
	for s, want := range map[string]uint32{"": 0x811c9dc5, "a": 0x050c5d7e, "disk_used": 0xb4386cf6, "started_at": 0x1243993c} {
		if got := Key(s); got != want {
			t.Errorf("Key(%q) = %#x, want %#x", s, got, want)
		}
	}
}

func TestBuildEntriesSkipsBadAndRepeated(t *testing.T) {
	in := []Entity{
		{ObjectID: "ok_one", Kind: KindSensor},
		{ObjectID: "Bad Id", Kind: KindSensor},
		{ObjectID: "", Kind: KindSensor},
		{ObjectID: strings.Repeat("a", 121), Kind: KindSensor},
		{ObjectID: "no_kind"},
		{ObjectID: "bad_kind", Kind: 99},
		{ObjectID: "ok_one", Kind: KindSwitch},
		{ObjectID: "ok_two", Name: "S\xffa\x00m\u00e4", Kind: KindSwitch},
	}
	out := buildEntries(in)
	if len(out) != 2 || out[0].ObjectID != "ok_one" || out[1].ObjectID != "ok_two" {
		t.Fatalf("got %+v", out)
	}
	if out[0].Name != "ok_one" {
		t.Errorf("empty name was not replaced by the object id: %q", out[0].Name)
	}
	if out[1].Name != "Sam\u00e4" {
		t.Errorf("name not cleaned: %q", out[1].Name)
	}
	if out[1].Key != Key("ok_two") {
		t.Error("wrong key")
	}
}

func TestBuildEntriesCap(t *testing.T) {
	var in []Entity
	for i := 0; i < MaxEntities+88; i++ {
		in = append(in, Entity{ObjectID: fmt.Sprintf("e%d", i), Kind: KindSensor})
	}
	if got := len(buildEntries(in)); got != MaxEntities {
		t.Fatalf("got %d entries, want %d", got, MaxEntities)
	}
}

func TestCleanText(t *testing.T) {
	if got := cleanText("a\tb\nc\x7fd\u0085e", 100); got != "abcde" {
		t.Errorf("control characters: %q", got)
	}
	if got := cleanText("a\xffb", 100); got != "ab" {
		t.Errorf("invalid UTF-8: %q", got)
	}
	long := strings.Repeat("\u00e9", 100)
	got := cleanText(long, 121)
	if len(got) != 120 || !utf8.ValidString(got) {
		t.Errorf("cut at a character boundary: len %d, valid %v", len(got), utf8.ValidString(got))
	}
	if got := cleanText("abc", 3); got != "abc" {
		t.Errorf("exact fit: %q", got)
	}
}

func TestNormalizeState(t *testing.T) {
	sensor := Entity{Kind: KindSensor}
	if st := normalizeState(sensor, State{Known: true, Number: float32(math.NaN())}); st.Known {
		t.Error("NaN stayed known")
	}
	if st := normalizeState(sensor, State{Known: true, Number: float32(math.Inf(1))}); st.Known {
		t.Error("Inf stayed known")
	}
	if st := normalizeState(sensor, State{Number: 5}); st != (State{}) {
		t.Errorf("unknown value kept data: %+v", st)
	}
	text := normalizeState(Entity{Kind: KindTextSensor}, State{Known: true, Text: "a\x00b"})
	if text.Text != "ab" {
		t.Errorf("text %q", text.Text)
	}
}

func TestStateMessage(t *testing.T) {
	sw := entry{Entity: Entity{Kind: KindSwitch}, Key: 1}
	if m := stateMessage(sw, State{}); m != nil {
		t.Errorf("unknown switch produced %T", m)
	}
	if m, ok := stateMessage(sw, State{Known: true, On: true}).(*proto.SwitchStateResponse); !ok || !m.State || m.Key != 1 {
		t.Errorf("switch state %+v", m)
	}
	se := entry{Entity: Entity{Kind: KindSensor}, Key: 2}
	if m, ok := stateMessage(se, State{}).(*proto.SensorStateResponse); !ok || !m.MissingState {
		t.Errorf("unknown sensor %+v", m)
	}
}

func TestShouldSend(t *testing.T) {
	now := time.Unix(1000, 0)
	known := func(n float32) State { return State{Known: true, Number: n} }
	cases := []struct {
		name string
		e    Entity
		last sentState
		had  bool
		cur  State
		want bool
	}{
		{"never sent", Entity{Kind: KindSensor}, sentState{}, false, known(1), true},
		{"unchanged", Entity{Kind: KindSensor}, sentState{State: known(1), at: now.Add(-time.Hour)}, true, known(1), false},
		{"changed", Entity{Kind: KindSensor}, sentState{State: known(1), at: now.Add(-time.Hour)}, true, known(2), true},
		{"below epsilon", Entity{Kind: KindSensor, Epsilon: 0.5}, sentState{State: known(1), at: now.Add(-time.Hour)}, true, known(1.2), false},
		{"at epsilon", Entity{Kind: KindSensor, Epsilon: 0.5}, sentState{State: known(1), at: now.Add(-time.Hour)}, true, known(1.5), true},
		{"too soon", Entity{Kind: KindSensor, MinInterval: time.Minute}, sentState{State: known(1), at: now.Add(-time.Second)}, true, known(2), false},
		{"interval over", Entity{Kind: KindSensor, MinInterval: time.Minute}, sentState{State: known(1), at: now.Add(-2 * time.Minute)}, true, known(2), true},
		{"became unknown", Entity{Kind: KindSensor}, sentState{State: known(1), at: now.Add(-time.Hour)}, true, State{}, true},
		{"still unknown", Entity{Kind: KindSensor}, sentState{at: now.Add(-time.Hour)}, true, State{}, false},
		{"text changed", Entity{Kind: KindTextSensor}, sentState{State: State{Known: true, Text: "a"}, at: now.Add(-time.Hour)}, true, State{Known: true, Text: "b"}, true},
		{"switch flipped", Entity{Kind: KindSwitch}, sentState{State: State{Known: true}, at: now.Add(-time.Hour)}, true, State{Known: true, On: true}, true},
		{"binary same", Entity{Kind: KindBinarySensor}, sentState{State: State{Known: true, On: true}, at: now.Add(-time.Hour)}, true, State{Known: true, On: true}, false},
	}
	for _, c := range cases {
		if got := shouldSend(c.e, c.last, c.had, c.cur, now); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

func TestRateLimiter(t *testing.T) {
	r := rateLimiter{max: 10}
	t0 := time.Unix(1000, 0)
	for i := 0; i < 10; i++ {
		if !r.take(t0.Add(time.Duration(i) * time.Millisecond)) {
			t.Fatalf("take %d refused", i)
		}
	}
	if r.take(t0.Add(500 * time.Millisecond)) {
		t.Fatal("11th take allowed in the same second")
	}
	if r.take(t0.Add(999 * time.Millisecond)) {
		t.Fatal("take allowed before the second ended")
	}
	if !r.take(t0.Add(time.Second)) {
		t.Fatal("take refused in the next second")
	}
}

func TestCommandGate(t *testing.T) {
	g := newCommandGate(5 * time.Second)
	t0 := time.Unix(1000, 0)
	if !g.begin("a", t0) {
		t.Fatal("first command refused")
	}
	if g.begin("a", t0) {
		t.Fatal("second command allowed while one runs")
	}
	if !g.begin("b", t0) {
		t.Fatal("another switch refused")
	}
	g.end("a", t0.Add(time.Second))
	if g.begin("a", t0.Add(3*time.Second)) {
		t.Fatal("command allowed inside the cooldown")
	}
	if !g.begin("a", t0.Add(6*time.Second+time.Millisecond)) {
		t.Fatal("command refused after the cooldown")
	}
}
