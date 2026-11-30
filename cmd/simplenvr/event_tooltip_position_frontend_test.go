package main

import "testing"

func TestFrontendEventTooltipPosition(t *testing.T) {
 runFrontendRegression(t, "tests/frontend/event-tooltip-position.cjs", "UTC")
}
