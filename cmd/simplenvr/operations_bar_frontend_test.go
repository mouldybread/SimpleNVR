package main

import "testing"

func TestFrontendOperationsBar(t *testing.T) {
	runFrontendRegression(t, "tests/frontend/operations-bar.cjs", "UTC")
}
