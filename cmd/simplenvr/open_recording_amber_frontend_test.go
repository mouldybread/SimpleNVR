package main

import "testing"

func TestFrontendOpenRecordingAmber(t *testing.T) {
	for _, zone := range []string{"UTC", "Asia/Hong_Kong", "America/Chicago"} {
		t.Run(zone, func(t *testing.T) {
			runFrontendRegression(t, "tests/frontend/open-recording-amber.cjs", zone)
			runFrontendRegression(t, "tests/frontend/open-recording-amber-canvas.cjs", zone)
		})
	}
}
