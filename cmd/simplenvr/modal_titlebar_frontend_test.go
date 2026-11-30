package main

import "testing"

func TestFrontendModalTitleBar(t *testing.T) {
 runFrontendRegression(t, "tests/frontend/modal-titlebar.cjs", "UTC")
}
