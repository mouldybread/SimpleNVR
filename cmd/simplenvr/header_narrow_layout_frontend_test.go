package main

import "testing"

func TestFrontendHeaderNarrowLayout(t *testing.T) {
 runFrontendRegression(t, "tests/frontend/header-narrow-layout.cjs", "UTC")
}
