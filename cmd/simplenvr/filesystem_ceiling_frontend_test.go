package main

import "testing"

func TestFrontendFilesystemCeiling(t *testing.T) {
	runFrontendRegression(t, "tests/frontend/filesystem-ceiling.cjs", "UTC")
}
