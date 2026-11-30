package main

import "testing"

func TestFrontendToolbarIconButtons(t *testing.T) {
 runFrontendRegression(t, "tests/frontend/toolbar-icon-buttons.cjs", "UTC")
}
