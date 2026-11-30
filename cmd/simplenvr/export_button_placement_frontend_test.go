package main

import "testing"

func TestFrontendExportButtonPlacement(t *testing.T) {
 runFrontendRegression(t, "tests/frontend/export-button-placement.cjs", "UTC")
}
