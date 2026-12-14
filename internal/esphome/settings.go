// Package esphome will let SimpleNVR appear to Home Assistant as an ESPHome
// device. See docs/design/esphome.md. This checkpoint only defines the
// on/off setting; the feature is off by default.
package esphome

// DefaultPort is the TCP port of the ESPHome native API.
const DefaultPort = 6053

// Settings is the part of the ESPHome integration that is saved in
// cameras.json. A missing value means the feature is off.
type Settings struct {
	Enabled bool `json:"enabled"`
}

// DefaultSettings returns the settings used when none are saved.
func DefaultSettings() Settings {
	return Settings{}
}
