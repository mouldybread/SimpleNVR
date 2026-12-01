package main

import "testing"

func TestFrontendHeaderAlignment(t *testing.T) {
 runFrontendRegression(t, "tests/frontend/header-alignment.cjs", "UTC")
}
