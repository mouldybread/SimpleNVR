package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"sort"
	"strings"

	"golang.org/x/sys/unix"
)

var errCameraDeletePersistence = errors.New("the camera list could not be saved")

type cameraDeletionDeps struct {
	validate func(id, dir string) error
	remove   func(ctx context.Context, dir string, guard func() error, onDeleted func()) (cameraRemoval, error)
	persist  func() error
}

func cameraDeletionDependencies(n *NVR) cameraDeletionDeps {
	return cameraDeletionDeps{validate: validateCameraPathName, remove: removeCameraDirectory, persist: n.save}
}

// cameraDeletionSummary adds up a removal request over all its cameras.
type cameraDeletionSummary struct {
	Removed  []string // camera names
	Files    int
	Missing  int
	Kept     int
	Failures int
	LeftIn   []string // folders that still hold something
}

func (s cameraDeletionSummary) incomplete() bool { return s.Kept > 0 || s.Failures > 0 }

func (s cameraDeletionSummary) message() string {
	var text strings.Builder
	switch len(s.Removed) {
	case 0:
		return "No cameras were removed."
	case 1:
		fmt.Fprintf(&text, "Removed %s.", s.Removed[0])
	default:
		fmt.Fprintf(&text, "Removed %d cameras.", len(s.Removed))
	}
	fmt.Fprintf(&text, " %s deleted.", countNoun(s.Files, "file"))
	if s.Missing == 1 && len(s.Removed) == 1 {
		text.WriteString(" Its folder was already gone.")
	} else if s.Missing > 0 {
		fmt.Fprintf(&text, " Folders already gone: %d.", s.Missing)
	}
	if s.Kept > 0 {
		fmt.Fprintf(&text, " Kept %s SimpleNVR did not create.", countNoun(s.Kept, "item"))
	}
	if s.Failures > 0 {
		fmt.Fprintf(&text, " Could not delete %s; the log has the reason.", countNoun(s.Failures, "item"))
	}
	if len(s.LeftIn) == 1 {
		fmt.Fprintf(&text, " See %s.", s.LeftIn[0])
	} else if len(s.LeftIn) > 1 {
		fmt.Fprintf(&text, " The log lists the %d folders.", len(s.LeftIn))
	}
	return text.String()
}

func countNoun(count int, noun string) string {
	if count == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", count, noun)
}

// deleteManagedCameras removes the selected cameras, or all of them when selection is
// nil, in ID order. A camera that is no longer registered counts as removed. A problem
// with one camera is recorded and the next one is still handled; only shutdown or a
// cancelled context ends the request early.
//
// Removing the registration is what was asked for, so files that cannot be deleted do
// not keep a camera in the list. They are reported with their folder instead.
//
// NVR.mu is never held across worker waits or filesystem work.
func deleteManagedCameras(ctx context.Context, n *NVR, selection []string, deps cameraDeletionDeps, progress func(done, total, files int, name string)) (cameraDeletionSummary, error) {
	var summary cameraDeletionSummary
	recordingControlMu.Lock()
	defer recordingControlMu.Unlock()
	if progress == nil {
		progress = func(int, int, int, string) {}
	}
	stopped := func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if n.shuttingDown.Load() {
			return errRecorderShuttingDown
		}
		return nil
	}
	if err := stopped(); err != nil {
		return summary, err
	}
	targets := cameraDeletionTargets(n, selection)
	var result error
	for index, item := range targets {
		if err := stopped(); err != nil {
			return summary, errors.Join(result, err)
		}
		report := func() { progress(index, len(targets), summary.Files, item.name) }
		report()
		removal, err := deleteManagedCamera(ctx, n, item, deps, stopped, func() { summary.Files++; report() })
		if err != nil {
			log.Printf("Removing camera %s: %v", item.id, err)
			result = errors.Join(result, fmt.Errorf("%s: %w", item.name, err))
			if stopped() != nil {
				return summary, result
			}
			if !errors.Is(err, errCameraDeletePersistence) {
				continue
			}
		}
		summary.Removed = append(summary.Removed, item.name)
		summary.Kept += removal.Kept
		summary.Failures += removal.Failures
		if removal.Missing {
			summary.Missing++
			log.Printf("Removing camera %s: its folder %s was already gone", item.id, item.dir)
		}
		if removal.Kept+removal.Failures > 0 {
			summary.LeftIn = append(summary.LeftIn, item.dir)
			reason := ""
			if removal.Err != nil {
				reason = fmt.Sprintf(" (first error: %v)", removal.Err)
			}
			log.Printf("Removing camera %s: %s kept, %d not deleted in %s%s", item.id, countNoun(removal.Kept, "item"), removal.Failures, item.dir, reason)
		}
	}
	return summary, result
}

type cameraDeletionTarget struct {
	id, name, dir string
	cam           *Camera
}

func cameraDeletionTargets(n *NVR, selection []string) []cameraDeletionTarget {
	n.mu.RLock()
	defer n.mu.RUnlock()
	ids := append([]string(nil), selection...)
	if selection == nil {
		for id := range n.cameras {
			ids = append(ids, id)
		}
		sort.Strings(ids)
	}
	targets := make([]cameraDeletionTarget, 0, len(ids))
	for _, id := range ids {
		if cam := n.cameras[id]; cam != nil {
			name := cam.Name
			if name == "" {
				name = id
			}
			targets = append(targets, cameraDeletionTarget{id, name, cam.RecordDir, cam})
		}
	}
	return targets
}

// deleteManagedCamera returns errCameraDeletePersistence when the camera is gone but the
// list on disk still has it. With any other error the camera is still registered.
func deleteManagedCamera(ctx context.Context, n *NVR, item cameraDeletionTarget, deps cameraDeletionDeps, stopped func() error, onDeleted func()) (cameraRemoval, error) {
	same := func() bool {
		return n.cameras[item.id] == item.cam && item.cam.ID == item.id && item.cam.RecordDir == item.dir
	}
	guard := func() error {
		if err := stopped(); err != nil {
			return err
		}
		n.mu.RLock()
		defer n.mu.RUnlock()
		if !same() {
			return errRecordingStateChanged
		}
		return nil
	}
	if err := deps.validate(item.id, item.dir); err != nil {
		return cameraRemoval{}, err
	}
	if err := guard(); err != nil {
		return cameraRemoval{}, err
	}
	stopManagedCamera(n, item.cam)
	// Saved so that a crash during a long deletion does not start this camera again. A
	// full disk can make this fail, and deleting the recordings is what frees the space.
	if err := deps.persist(); err != nil {
		log.Printf("Removing camera %s: the stop could not be saved, deleting anyway: %v", item.id, err)
	}
	// A finishing worker may need the media lease, so it is taken after the stop.
	lease, err := recordingMediaOwnership.acquire(ctx)
	if err != nil {
		return cameraRemoval{}, err
	}
	defer lease.release()
	// The wait can be long. Shutdown or another change may have come first.
	if err := guard(); err != nil {
		return cameraRemoval{}, err
	}
	removal, err := deps.remove(ctx, item.dir, guard, onDeleted)
	if err != nil {
		return removal, err
	}
	n.mu.Lock()
	if !same() {
		n.mu.Unlock()
		return removal, errRecordingStateChanged
	}
	delete(n.cameras, item.id)
	order := make([]string, 0, len(n.cameraOrder))
	for _, id := range n.cameraOrder {
		if id != item.id {
			order = append(order, id)
		}
	}
	n.cameraOrder = order
	n.mu.Unlock()
	// A camera added later at the same path must not see old day totals.
	evictCameraDiskUsage(item.dir)
	if err := deps.persist(); err != nil {
		return removal, fmt.Errorf("%w, so it can come back after a restart: %w", errCameraDeletePersistence, err)
	}
	return removal, nil
}

// serveCameraDeletion runs a removal as an operation the page can follow. It does not
// stop when the browser goes away or a proxy gives up waiting.
func serveCameraDeletion(w http.ResponseWriter, r *http.Request, n *NVR, selection []string, deps cameraDeletionDeps, tracker *operationTracker) bool {
	title := "Removing camera"
	if selection == nil {
		title = "Removing all cameras"
	}
	op := tracker.start(title)
	w.Header().Set(operationHeader, "1")
	summary, err := deleteManagedCameras(context.WithoutCancel(r.Context()), n, selection, deps, func(done, total, files int, name string) {
		op.progress(done, total, fmt.Sprintf("%s. %s deleted so far.", name, countNoun(files, "file")))
	})
	if err != nil {
		text := "Not everything was removed. " + err.Error()
		if len(summary.Removed) > 0 {
			text = summary.message() + " Not everything went well: " + err.Error()
		}
		op.finish(operationFailed, text)
		if errors.Is(err, errRecorderShuttingDown) {
			recordingError(w, errRecorderShuttingDown)
		} else {
			http.Error(w, text, http.StatusInternalServerError)
		}
		return false
	}
	state := operationDone
	if summary.incomplete() {
		state = operationWarning
	}
	text := summary.message()
	if len(summary.Removed) == 0 {
		text = "The camera was already removed."
		if selection == nil {
			text = "There were no cameras to remove."
		}
	}
	op.finish(state, text)
	return true
}

func sameCameraDeleteEntry(a, b *unix.Stat_t) bool {
	return a.Dev == b.Dev && a.Ino == b.Ino && a.Mode == b.Mode && a.Size == b.Size && a.Mtim == b.Mtim && a.Ctim == b.Ctim
}

func openCameraDeleteDirectory(parent int, name string) (*os.File, error) {
	fd, err := unix.Openat(parent, name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(fd), "camera-delete-directory"), nil
}
