package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

func newCameraFolder(t *testing.T, files ...string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "camera")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range files {
		putCleanupFixture(t, filepath.Join(dir, name), "data")
	}
	return dir
}

func mustBeGone(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatal("still there:", path, err)
	}
}

func TestCameraFolderRemovalDeletesEverythingSimpleNVRWrote(t *testing.T) {
	dir := newCameraFolder(t,
		"old.mp4", "20261209_063318_HALL_id_cd37.mp4.tmp",
		"20261110/20261110_100000_E20261110_101000_id.mp4", "20261110/odd-name.mp4", "20261110/open.mp4.tmp",
		"buffer/pre.mp4", "temp/event-1/input.mp4", "temp/event-1/recovery.json", "temp/event-1/deeper/list.txt")
	seen := 0
	removal, err := removeCameraDirectory(context.Background(), dir, deletionGuard, func() { seen++ })
	if err != nil || removal != (cameraRemoval{Files: 9}) || seen != 9 {
		t.Fatalf("%+v %v seen=%d", removal, err, seen)
	}
	mustBeGone(t, dir)
}

// Files removed by hand used to make a camera impossible to remove.
func TestCameraFolderRemovalAcceptsAMissingFolder(t *testing.T) {
	for _, dir := range []string{filepath.Join(t.TempDir(), "gone"), filepath.Join(t.TempDir(), "no-parent", "gone")} {
		removal, err := removeCameraDirectory(context.Background(), dir, deletionGuard, nil)
		if err != nil || removal != (cameraRemoval{Missing: true}) {
			t.Fatalf("%+v %v", removal, err)
		}
	}
}

func TestCameraFolderRemovalSkipsFilesThatVanishMeanwhile(t *testing.T) {
	dir := newCameraFolder(t, "a.mp4", "b.mp4", "20261110/c.mp4", "temp/event/d.mp4")
	removal, err := removeCameraDirectoryWith(context.Background(), dir, deletionGuard, nil, func(root *os.Root, name string) error {
		if err := root.RemoveAll(name); err != nil {
			t.Fatal(err)
		}
		return root.Remove(name)
	})
	if err != nil || removal != (cameraRemoval{}) {
		t.Fatalf("%+v %v", removal, err)
	}
	mustBeGone(t, dir)
}

func TestCameraFolderRemovalKeepsForeignEntriesAndDeletesTheRest(t *testing.T) {
	outside := t.TempDir()
	target := filepath.Join(outside, "keep.mp4")
	putCleanupFixture(t, target, "outside")
	dir := newCameraFolder(t, "a.mp4", "notes.txt", "mine/clip.mp4", "20261110/b.mp4", "20261110/notes.txt", "20261110/nested/c.mp4", "temp/event/d.mp4")
	for link, to := range map[string]string{"link.mp4": target, "20261111": outside, "buffer": outside, "temp/event/link": outside} {
		if err := os.Symlink(to, filepath.Join(dir, link)); err != nil {
			t.Fatal(err)
		}
	}
	if err := unix.Mkfifo(filepath.Join(dir, "pipe.mp4"), 0600); err != nil {
		t.Fatal(err)
	}
	removal, err := removeCameraDirectory(context.Background(), dir, deletionGuard, nil)
	// notes.txt twice, mine, nested, three links and the pipe stay.
	if err != nil || removal.Kept != 8 || removal.Failures != 0 || removal.Files != 4 {
		t.Fatalf("%+v %v", removal, err)
	}
	for _, name := range []string{"notes.txt", "mine/clip.mp4", "20261110/notes.txt", "20261110/nested/c.mp4"} {
		assertPublicationBytes(t, filepath.Join(dir, name), "data")
	}
	assertPublicationBytes(t, target, "outside")
	for _, name := range []string{"a.mp4", "20261110/b.mp4", "temp"} {
		mustBeGone(t, filepath.Join(dir, name))
	}
}

func TestCameraFolderRemovalNeverFollowsALinkedCameraFolder(t *testing.T) {
	outside := t.TempDir()
	putCleanupFixture(t, filepath.Join(outside, "keep.mp4"), "outside")
	dir := filepath.Join(t.TempDir(), "camera")
	if err := os.Symlink(outside, dir); err != nil {
		t.Fatal(err)
	}
	removal, err := removeCameraDirectory(context.Background(), dir, deletionGuard, nil)
	if err != nil || removal != (cameraRemoval{Kept: 1}) {
		t.Fatalf("%+v %v", removal, err)
	}
	assertPublicationBytes(t, filepath.Join(outside, "keep.mp4"), "outside")
}

func TestCameraFolderRemovalContinuesPastAFailure(t *testing.T) {
	dir := newCameraFolder(t, "a.mp4", "b.mp4", "20261110/c.mp4")
	removal, err := removeCameraDirectoryWith(context.Background(), dir, deletionGuard, nil, func(root *os.Root, name string) error {
		if name == "a.mp4" {
			return os.ErrPermission
		}
		return root.Remove(name)
	})
	if err != nil || removal.Failures != 1 || removal.Files != 2 || removal.Kept != 0 || !errors.Is(removal.Err, os.ErrPermission) {
		t.Fatalf("%+v %v", removal, err)
	}
	mustBeGone(t, filepath.Join(dir, "b.mp4"))
	mustBeGone(t, filepath.Join(dir, "20261110"))
	assertPublicationBytes(t, filepath.Join(dir, "a.mp4"), "data")
}

func TestCameraFolderRemovalReportsALateFile(t *testing.T) {
	dir := newCameraFolder(t, "a.mp4")
	removal, err := removeCameraDirectoryWith(context.Background(), dir, deletionGuard, nil, func(root *os.Root, name string) error {
		if name == "camera" {
			putCleanupFixture(t, filepath.Join(dir, "late.mp4"), "late")
		}
		return root.Remove(name)
	})
	if err != nil || removal.Kept != 1 {
		t.Fatalf("%+v %v", removal, err)
	}
	assertPublicationBytes(t, filepath.Join(dir, "late.mp4"), "late")
}

func TestCameraFolderRemovalStopsAtTheGuard(t *testing.T) {
	dir := newCameraFolder(t, "a.mp4", "b.mp4", "c.mp4")
	deleted := 0
	guard := func() error {
		if deleted == 1 {
			return errRecorderShuttingDown
		}
		return nil
	}
	removal, err := removeCameraDirectory(context.Background(), dir, guard, func() { deleted++ })
	if !errors.Is(err, errRecorderShuttingDown) || removal.Files != 1 {
		t.Fatalf("%+v %v", removal, err)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 2 {
		t.Fatal(entries, err)
	}
}

func TestCameraFolderRemovalHasNoFileLimit(t *testing.T) {
	dir := newCameraFolder(t)
	const files = 9000
	for i := 0; i < files; i++ {
		file, err := os.CreateTemp(dir, "entry-*.mp4")
		if err != nil {
			t.Fatal(err)
		}
		file.Close()
	}
	removal, err := removeCameraDirectory(context.Background(), dir, deletionGuard, nil)
	if err != nil || removal != (cameraRemoval{Files: files}) {
		t.Fatalf("%+v %v", removal, err)
	}
	mustBeGone(t, dir)
}

// batchFixture registers cameras a, b, c and d: a normal, b without a folder, c with a
// foreign file and leftovers in temp/, d refused by validation.
func batchFixture(t *testing.T) (*NVR, string, cameraDeletionDeps, *[]persistedState) {
	t.Helper()
	root := t.TempDir()
	n := &NVR{cameras: map[string]*Camera{}, cameraOrder: []string{"d", "c", "b", "a"}}
	for _, id := range []string{"a", "b", "c", "d"} {
		n.cameras[id] = &Camera{ID: id, Name: strings.ToUpper(id), RecordDir: filepath.Join(root, id), IsRecording: true}
	}
	for _, name := range []string{"a/one.mp4", "a/two.mp4", "c/three.mp4", "c/temp/event/in.mp4", "c/notes.txt", "d/four.mp4"} {
		putCleanupFixture(t, filepath.Join(root, name), "data")
	}
	saves := &[]persistedState{}
	deps := cameraDeletionDeps{remove: removeCameraDirectory,
		validate: func(id, _ string) error {
			if id == "d" {
				return errors.New("unsafe path")
			}
			return nil
		},
		persist: func() error { *saves = append(*saves, deletionSnapshot(n)); return nil }}
	return n, root, deps, saves
}

func TestRemovingAllCamerasContinuesPastEveryProblem(t *testing.T) {
	n, root, deps, saves := batchFixture(t)
	summary, err := deleteManagedCameras(context.Background(), n, nil, deps, nil)
	if err == nil || !strings.Contains(err.Error(), "D: unsafe path") {
		t.Fatal(err)
	}
	if strings.Join(summary.Removed, "") != "ABC" || summary.Files != 4 || summary.Missing != 1 || summary.Kept != 1 || summary.Failures != 0 || len(summary.LeftIn) != 1 || summary.LeftIn[0] != filepath.Join(root, "c") {
		t.Fatalf("%+v", summary)
	}
	last := (*saves)[len(*saves)-1]
	if len(n.cameras) != 1 || strings.Join(n.cameraOrder, "") != "d" || len(last.Cameras) != 1 || strings.Join(last.CameraOrder, "") != "d" {
		t.Fatal("wrong registry", n.cameraOrder, last.CameraOrder)
	}
	assertPublicationBytes(t, filepath.Join(root, "c", "notes.txt"), "data")
	mustBeGone(t, filepath.Join(root, "c", "temp"))
	assertPublicationBytes(t, filepath.Join(root, "d", "four.mp4"), "data")
	if len(recordingMediaOwnership.token) != 0 {
		t.Fatal("media lease leaked")
	}
}

// A full disk makes the save fail until recordings are deleted.
func TestCameraRemovalGoesOnWhenTheStopCannotBeSaved(t *testing.T) {
	for _, recovers := range []bool{true, false} {
		n, root, deps, _ := batchFixture(t)
		saves := 0
		deps.persist = func() error {
			saves++
			if saves == 1 || !recovers {
				return unix.ENOSPC
			}
			return nil
		}
		summary, err := deleteManagedCameras(context.Background(), n, []string{"a"}, deps, nil)
		if len(summary.Removed) != 1 || n.cameras["a"] != nil {
			t.Fatalf("not removed: %+v", summary)
		}
		mustBeGone(t, filepath.Join(root, "a"))
		if recovers != (err == nil) || (!recovers && (!errors.Is(err, errCameraDeletePersistence) || !errors.Is(err, unix.ENOSPC))) {
			t.Fatal(recovers, err)
		}
	}
}

func TestCameraRemovalMessages(t *testing.T) {
	for want, summary := range map[string]cameraDeletionSummary{
		"Removed HALL. 1 file deleted.":                                 {Removed: []string{"HALL"}, Files: 1},
		"Removed HALL. 0 files deleted. Its folder was already gone.":   {Removed: []string{"HALL"}, Missing: 1},
		"Removed 3 cameras. 12 files deleted. Folders already gone: 2.": {Removed: []string{"a", "b", "c"}, Files: 12, Missing: 2},
		"Removed HALL. 2 files deleted. Kept 1 item SimpleNVR did not create. Could not delete 2 items; the log has the reason. See /recordings/x.": {
			Removed: []string{"HALL"}, Files: 2, Kept: 1, Failures: 2, LeftIn: []string{"/recordings/x"}},
	} {
		if got := summary.message(); got != want {
			t.Errorf("got  %q\nwant %q", got, want)
		}
	}
}

func TestServeCameraDeletionReportsAnOperation(t *testing.T) {
	post := func(n *NVR, selection []string, deps cameraDeletionDeps, gone bool) (operationView, *httptest.ResponseRecorder) {
		tracker := newOperationTracker()
		ctx, cancel := context.WithCancel(context.Background())
		if gone {
			cancel()
		}
		defer cancel()
		w := httptest.NewRecorder()
		serveCameraDeletion(w, httptest.NewRequest(http.MethodPost, "/", nil).WithContext(ctx), n, selection, deps, tracker)
		views := tracker.list()
		if len(views) != 1 || w.Header().Get(operationHeader) != "1" {
			t.Fatal("operation not reported", views)
		}
		return views[0], w
	}
	n, _, deps, _ := batchFixture(t)
	// The browser went away before the removal started: it still runs.
	if op, w := post(n, []string{"b"}, deps, true); op.State != operationDone || w.Code != http.StatusOK || op.Detail != "Removed B. 0 files deleted. Its folder was already gone." || op.Total != 1 {
		t.Fatalf("%+v %d", op, w.Code)
	}
	if op, w := post(n, []string{"b"}, deps, false); op.State != operationDone || w.Code != http.StatusOK || op.Detail != "The camera was already removed." {
		t.Fatalf("%+v %d", op, w.Code)
	}
	if op, w := post(n, []string{"c"}, deps, false); op.State != operationWarning || w.Code != http.StatusOK {
		t.Fatalf("%+v %d", op, w.Code)
	}
	if op, w := post(n, nil, deps, false); op.State != operationFailed || w.Code != http.StatusInternalServerError || !strings.Contains(op.Detail, "Removed A. 2 files deleted. Not everything went well: D: unsafe path") {
		t.Fatalf("%+v %d", op, w.Code)
	}
	n.shuttingDown.Store(true)
	if op, w := post(n, nil, deps, false); op.State != operationFailed || w.Code != http.StatusServiceUnavailable {
		t.Fatalf("%+v %d", op, w.Code)
	}
}

func TestDeletingAllRecordingsAcceptsAMissingCameraFolder(t *testing.T) {
	n, root, _, _ := batchFixture(t)
	w := httptest.NewRecorder()
	tracker := newOperationTracker()
	serveTrackedPublishedDeletion(w, httptest.NewRequest(http.MethodPost, "/", nil), n, tracker)
	var got struct {
		Success  bool
		Deleted  int
		Failures int
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || !got.Success || got.Deleted != 4 || got.Failures != 0 {
		t.Fatal(w.Body.String(), err)
	}
	mustBeGone(t, filepath.Join(root, "a", "one.mp4"))
	if views := tracker.list(); len(views) != 0 {
		t.Fatal("an answered request kept its outcome", views)
	}
}
