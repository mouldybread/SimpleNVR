package main

import "testing"

func TestFrontendPlaybackContinuation(t *testing.T) {
 for _, zone := range []string{"UTC", "Asia/Hong_Kong", "America/Chicago"} {
  t.Run(zone, func(t *testing.T) {
   runFrontendRegression(t, "tests/frontend/playback-continuation.cjs", zone)
  })
 }
}

func TestFrontendMultiCameraContinuation(t *testing.T) {
 for _, zone := range []string{"UTC", "Asia/Hong_Kong", "America/Chicago"} {
  t.Run(zone, func(t *testing.T) {
   runFrontendRegression(t, "tests/frontend/multi-camera-continuation.cjs", zone)
  })
 }
}
