package main

import "testing"

func TestFrontendCameraAddRefresh(t *testing.T) {
	runFrontendRegression(t, "tests/frontend/camera-add-refresh.cjs", "UTC")
}
