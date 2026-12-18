package main

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

// The statistics folder lives under the recordings root, beside the camera folders and .auth. These tests pin
// that nothing which walks the root or serves from it reaches it. The other scanners (timeline, disk usage,
// export planning, retention and filesystem pruning) open only registered camera folders, never the root.

var resStatTreeFiles = []string{
	".stats/raw/20261218.csv",
	".stats/daily/20261217.json",
	".stats/history.csv",
	".stats/state.json",
	".stats/stray.mp4",
}

func resStatWriteTree(t *testing.T, root string, files []string) {
	t.Helper()
	for _, name := range files {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("data"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestResStatFolderIsNotServed(t *testing.T) {
	root := t.TempDir()
	resStatWriteTree(t, root, resStatTreeFiles)
	n := &NVR{cameras: map[string]*Camera{}}
	for _, path := range []string{
		"/recordings/.stats/raw/20261218.csv",
		"/recordings/.stats/daily/20261217.json",
		"/recordings/.stats/history.csv",
		"/recordings/.stats/state.json",
		"/recordings/.stats/stray.mp4",
		"/recordings/.stats",
		"/recordings/.stats/",
	} {
		w := httptest.NewRecorder()
		servePrivateRecordingAt(w, httptest.NewRequest("GET", path, nil), n, root)
		if w.Code != 404 {
			t.Errorf("%s was served with status %d", path, w.Code)
		}
	}
}

func TestResStatFolderIsIgnoredByOrphanCleanup(t *testing.T) {
	root := t.TempDir()
	resStatWriteTree(t, root, append([]string{".auth/credentials.json"}, resStatTreeFiles...))
	orphan := filepath.Join(root, "orphan")
	if err := os.MkdirAll(orphan, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(orphan, "a.mp4"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	result, err := cleanupOrphanedAt(root, map[string]bool{})
	if err != nil {
		t.Fatal(err)
	}
	if result.Count != 1 {
		t.Fatalf("the visible orphan should have been cleaned, which proves the scan ran: %+v", result)
	}
	for _, name := range append([]string{".auth/credentials.json"}, resStatTreeFiles...) {
		if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(name))); err != nil {
			t.Errorf("%s must be left alone by orphan cleanup: %v", name, err)
		}
	}
}
