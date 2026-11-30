package main

import "testing"

func TestFrontendExportPanelRangeAndMessages(t *testing.T) {
 runFrontendRegression(t, "tests/frontend/export-panel-range-and-messages.cjs", "UTC")
}
