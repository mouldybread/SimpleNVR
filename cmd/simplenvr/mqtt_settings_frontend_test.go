package main

import "testing"

func TestFrontendMQTTSettings(t *testing.T) {
 runFrontendRegression(t, "tests/frontend/mqtt-settings.cjs", "UTC")
}
