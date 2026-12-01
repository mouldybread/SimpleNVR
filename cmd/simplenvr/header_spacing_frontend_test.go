package main

import "testing"

func TestFrontendHeaderSpacing(t *testing.T) {
 runFrontendRegression(t, "tests/frontend/header-spacing.cjs", "UTC")
}
