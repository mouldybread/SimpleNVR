package main

import "testing"

func TestFrontendRecordingControlFeedback(t *testing.T) {
 runFrontendRegression(t, "tests/frontend/recording-control-feedback.cjs", "UTC")
}
