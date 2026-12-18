package main

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestOpenRecordingGenerationAndIdentity(t *testing.T) {
	r := newOpenRecordingRegistry()
	if g := r.generationFor("cam"); g != 0 {
		t.Fatalf("generation before any session: %d", g)
	}
	if _, ok := r.current("cam"); ok {
		t.Fatal("state exists before any session")
	}
	r.begin("cam", "Front_x", true)
	s1, ok := r.current("cam")
	if !ok || !s1.Running || !s1.Hybrid || s1.ID == "" || s1.Generation == 0 || s1.Label != "Front_x" {
		t.Fatalf("state after begin: %+v", s1)
	}

	// A segment closing for some other session must change nothing.
	r.rotate("cam", "Other_y", "20260101_000000_Other_y.mp4.tmp")
	r.end("cam", "Other_y")
	if s, _ := r.current("cam"); s.ID != s1.ID || s.Generation != s1.Generation || !s.Running {
		t.Fatalf("a stale session changed the registry: %+v", s)
	}

	r.rotate("cam", "Front_x", "20260101_000000_Front_x.mp4.tmp")
	s2, _ := r.current("cam")
	if s2.ID == s1.ID || s2.Generation <= s1.Generation || !s2.Running {
		t.Fatalf("rotation did not replace the id and raise the generation: %+v then %+v", s1, s2)
	}

	r.end("cam", "Front_x")
	s3, _ := r.current("cam")
	if s3.Running || s3.ID != "" || s3.Generation <= s2.Generation {
		t.Fatalf("end did not stop the session and raise the generation: %+v", s3)
	}

	r.begin("cam", "Front_y", false)
	s4, _ := r.current("cam")
	if !s4.Running || s4.Hybrid || s4.ID == "" || s4.ID == s2.ID || s4.Generation <= s3.Generation {
		t.Fatalf("a new session did not start cleanly: %+v", s4)
	}

	// One counter serves every camera, so a value is never reused.
	r.begin("other", "Back_z", true)
	if r.generationFor("other") <= s4.Generation {
		t.Fatal("generations are not unique across cameras")
	}
}

func TestOpenRecordingResolveBindsOneFileAndSkipsClosedOnes(t *testing.T) {
	dir := t.TempDir()
	label := "Front_x"
	name := func(stamp string) string { return stamp + "_" + label + ".mp4.tmp" }
	touch := func(n string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, n), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	first, second := name("20260101_000000"), name("20260101_001000")
	touch(first)
	touch(name("20261301_000000"))                  // not a valid stamp
	touch("20260101_002000_Other.mp4.tmp")           // another session's file
	touch("20260101_003000_" + label + ".mp4")      // not a temporary file
	if err := os.Mkdir(filepath.Join(dir, name("20260101_004000")), 0o700); err != nil { // not a regular file
		t.Fatal(err)
	}

	r := newOpenRecordingRegistry()
	r.begin("cam", label, true)
	s1, _ := r.current("cam")
	state, got, err := r.resolve(s1.ID, dir)
	if err != nil || got != first || state.File != first || state.CameraID != "cam" {
		t.Fatalf("first resolve: %q %+v %v", got, state, err)
	}

	// The binding is sticky: a newer file does not move an id that already has one.
	touch(second)
	if _, got, err = r.resolve(s1.ID, dir); err != nil || got != first {
		t.Fatalf("binding moved: %q %v", got, err)
	}

	// The first file closes. The old id stops working. Until the muxer creates its next file, the closed file
	// is not taken for the open one.
	os.Remove(filepath.Join(dir, second))
	r.rotate("cam", label, first)
	if _, _, err = r.resolve(s1.ID, dir); !errors.Is(err, errOpenRecordingUnavailable) {
		t.Fatalf("old id still resolves: %v", err)
	}
	s2, _ := r.current("cam")
	if _, _, err = r.resolve(s2.ID, dir); !errors.Is(err, errOpenRecordingUnavailable) {
		t.Fatalf("closed file taken for the open one: %v", err)
	}
	touch(second)
	if _, got, err = r.resolve(s2.ID, dir); err != nil || got != second {
		t.Fatalf("next file not found: %q %v", got, err)
	}

	// A folder that does not exist is unavailable, not an error that leaks the path.
	if _, _, err = r.resolve(s2.ID, filepath.Join(dir, "missing")); err != nil {
		t.Fatalf("a bound id needs no directory read: %v", err)
	}
	r.rotate("cam", label, second)
	s3, _ := r.current("cam")
	if _, _, err = r.resolve(s3.ID, filepath.Join(dir, "missing")); !errors.Is(err, errOpenRecordingUnavailable) {
		t.Fatalf("missing folder: %v", err)
	}
}

func TestOpenRecordingResolveRefusesUnreadableSessions(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "20260101_000000_Front_x.mp4.tmp"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	r := newOpenRecordingRegistry()
	if _, _, err := r.resolve("id_unknown", dir); !errors.Is(err, errOpenRecordingUnavailable) {
		t.Fatalf("unknown id: %v", err)
	}

	// A session that writes a normal MP4 has nothing readable while it grows.
	r.begin("plain", "Front_x", false)
	plain, _ := r.current("plain")
	if _, _, err := r.resolve(plain.ID, dir); !errors.Is(err, errOpenRecordingUnavailable) {
		t.Fatalf("non-hybrid session resolved: %v", err)
	}

	r.begin("hybrid", "Front_x", true)
	hs, _ := r.current("hybrid")
	if _, _, err := r.resolve(hs.ID, dir); err != nil {
		t.Fatalf("hybrid session did not resolve: %v", err)
	}
	r.end("hybrid", "Front_x")
	if _, _, err := r.resolve(hs.ID, dir); !errors.Is(err, errOpenRecordingUnavailable) {
		t.Fatalf("ended session resolved: %v", err)
	}
}
