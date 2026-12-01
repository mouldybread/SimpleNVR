package main

import "testing"

func TestFrontendHeaderIconBox(t *testing.T) {
 runFrontendRegression(t, "tests/frontend/header-icon-box.cjs", "UTC")
}
