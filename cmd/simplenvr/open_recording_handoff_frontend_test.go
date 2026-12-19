package main

import "testing"

func TestFrontendOpenRecordingHandoff(t *testing.T) {
	for _, zone := range []string{"UTC", "Asia/Hong_Kong", "America/Chicago"} {
		t.Run(zone, func(t *testing.T) {
			runFrontendRegression(t, "tests/frontend/open-recording-handoff.cjs", zone)
		})
	}
}
