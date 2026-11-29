package main

import "testing"

func TestFrontendRetentionDays(t *testing.T) {
	runFrontendRegression(t, "tests/frontend/retention-days.cjs", "UTC")
}
