package esphome

import (
	"encoding/json"
	"testing"
)

func TestDefaultSettingsAreOff(t *testing.T) {
	if DefaultSettings().Enabled {
		t.Fatal("ESPHome integration must be off by default")
	}
}

func TestMissingKeyMeansOff(t *testing.T) {
	var s Settings
	if err := json.Unmarshal([]byte(`{}`), &s); err != nil {
		t.Fatal(err)
	}
	if s.Enabled {
		t.Fatal("an empty document must leave the feature off")
	}
}

func TestSettingsRoundTrip(t *testing.T) {
	data, err := json.Marshal(Settings{Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	var got Settings
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	if !got.Enabled {
		t.Fatalf("round trip lost the value: %s", data)
	}
}
