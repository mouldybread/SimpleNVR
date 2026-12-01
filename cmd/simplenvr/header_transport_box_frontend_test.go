package main

import "testing"

func TestFrontendHeaderTransportBox(t *testing.T) {
 runFrontendRegression(t, "tests/frontend/header-transport-box.cjs", "UTC")
}
