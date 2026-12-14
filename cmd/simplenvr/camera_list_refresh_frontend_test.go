package main

import "testing"

func TestFrontendCameraListRefresh(t *testing.T) {
	runFrontendRegression(t, "tests/frontend/camera-list-refresh.cjs", "UTC")
}
