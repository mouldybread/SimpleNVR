package main

import "testing"

func TestFrontendESPHomeSettings(t *testing.T) {
	runFrontendRegression(t, "tests/frontend/esphome-settings.cjs", "UTC")
}
