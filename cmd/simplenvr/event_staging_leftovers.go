package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

// Earlier versions kept every event's working files, and a stop between
// publication and cleanup still leaves a set behind. This pass runs once after
// each start and gives those sets the check a new event gets: a set is deleted
// if its published clip contains all of its footage. If the clip is gone, it was
// removed by age, by the disk limit or by the user, and the set follows it. A set
// whose event never got a clip is published as a partial clip.

const (
	eventLeftoverDelay = 30 * time.Second // let the recorders start first
	eventLeftoverPause = time.Second      // between sets, to stay light on the disk
)

var (
	errLeftoverUnpublished = errors.New("no complete clip was published")
	errLeftoverPublished   = errors.New("the interrupted event is now published as a partial clip")
	errLeftoverUnclear     = errors.New("the folder could not be verified")
)

type eventLeftovers struct {
	camera *Camera
	id     string
	dir    string
	sets   []string
}

// listEventLeftovers must run before any recorder starts. Sets created later
// belong to running events and are never in the list.
func listEventLeftovers(n *NVR) []eventLeftovers {
	n.mu.RLock()
	defer n.mu.RUnlock()
	var out []eventLeftovers
	for id, cam := range n.cameras {
		temp := filepath.Join(cam.RecordDir, "temp")
		if info, err := os.Lstat(temp); err != nil || !info.IsDir() {
			continue
		}
		entries, err := os.ReadDir(temp)
		if err != nil {
			log.Printf("Unable to list old event working files for camera %s: %v", id, err)
			continue
		}
		found := eventLeftovers{camera: cam, id: id, dir: cam.RecordDir}
		for _, entry := range entries {
			if entry.IsDir() && recoveryStagingName.MatchString(entry.Name()) {
				found.sets = append(found.sets, entry.Name())
			}
		}
		if len(found.sets) > 0 {
			out = append(out, found)
		}
	}
	return out
}

func cleanEventLeftovers(ctx context.Context, n *NVR, cameras []eventLeftovers, delay, pause time.Duration) {
	if len(cameras) == 0 || !waitContext(ctx, delay) {
		return
	}
	for _, c := range cameras {
		var deleted, clipGone, published, unpublished, incomplete, unclear int
		var freed int64
		for _, set := range c.sets {
			size, gone, err := cleanEventLeftover(ctx, n, c, set)
			if errors.Is(err, errLeftoverUnpublished) {
				if done, failed := recoverInterruptedEvent(ctx, n, c, set); done {
					err = errLeftoverPublished
				} else if failed != nil {
					err = failed
				}
			}
			if ctx.Err() != nil {
				return
			}
			switch {
			case err == nil:
				deleted++
				freed += size
				if gone {
					clipGone++
				}
			case errors.Is(err, errLeftoverPublished):
				published++
			case errors.Is(err, errLeftoverUnpublished):
				unpublished++
			case errors.Is(err, errEventClipIncomplete), errors.Is(err, errEventNoVideo):
				incomplete++
			default:
				unclear++
				log.Printf("Old event working files %s for camera %s are kept: %v", set, c.id, err)
			}
			if !waitContext(ctx, pause) {
				return
			}
		}
		log.Printf("Old event working files for camera %s: deleted %d (%.1f MB freed), %d of them because their clip was already deleted; published %d interrupted events as partial clips; kept %d without a complete clip, %d whose clip lacks footage, %d that could not be verified",
			c.id, deleted, float64(freed)/1e6, clipGone, published, unpublished, incomplete, unclear)
	}
}

// cleanEventLeftover returns the bytes that no other name still refers to, and
// whether the clip was already gone. No lease is held during the comparison; the
// pinned files and the clip are checked again before every deletion.
func cleanEventLeftover(ctx context.Context, n *NVR, c eventLeftovers, set string) (freed int64, gone bool, result error) {
	dir := filepath.Join(c.dir, "temp", set)
	inventory, output, m, err := pinEventLeftover(ctx, c, dir)
	defer func() {
		result = errors.Join(result, inventory.Close(), output.Close())
	}()
	if err != nil {
		return 0, gone, err
	}
	gone = output == nil
	if !gone {
		if err := compareLeftover(ctx, inventory, m, dir, output.path); err != nil {
			return 0, false, err
		}
	}
	for _, entry := range inventory.entries {
		var stat unix.Stat_t
		if err := unix.Fstat(int(entry.file.Fd()), &stat); err != nil {
			return 0, gone, err
		}
		if stat.Nlink == 1 {
			freed += stat.Size
		}
	}
	// Once deletion starts it finishes, also when the server is stopping.
	releaseCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), recordingFinalizeGrace)
	defer cancel()
	lease, err := recordingMediaOwnership.acquire(ctx)
	if err != nil {
		return 0, gone, err
	}
	defer lease.release()
	guard := func() error {
		n.mu.RLock()
		current := n.cameras[c.id] == c.camera && c.camera.RecordDir == c.dir
		n.mu.RUnlock()
		if !current {
			return errLeftoverUnclear
		}
		if gone {
			return leftoverClipAbsent(c, m)
		}
		return output.check(releaseCtx, lease)
	}
	released, err := releaseOwnedStagingLeased(releaseCtx, lease, inventory, guard)
	if err == nil && !released.Complete {
		err = errLeftoverUnclear
	}
	return freed, gone, err
}

func compareLeftover(ctx context.Context, inventory *ownedStagingInventory, m *eventRecoveryManifest, dir, clip string) error {
	files := make([]string, len(m.Inputs))
	for i, input := range m.Inputs {
		files[i] = filepath.Join(dir, input.Name)
	}
	join, err := readLeftoverJoin(ctx, inventory, files)
	if err != nil {
		return err
	}
	return checkEventClipComplete(ctx, files, join, filepath.Join(dir, m.CaptureName), clip)
}

// leftoverClipPaths lists every place where a published clip can be.
func leftoverClipPaths(c eventLeftovers, m *eventRecoveryManifest) []string {
	paths := []string{filepath.Join(c.dir, m.OutputPublished)}
	if stamp, err := parseStampedName(m.OutputPublished); err == nil {
		paths = append(paths, filepath.Join(c.dir, stampedDayName(stamp.Start), m.OutputPublished))
	}
	return paths
}

// leftoverClipAbsent accepts only a definite "does not exist" for every place.
func leftoverClipAbsent(c eventLeftovers, m *eventRecoveryManifest) error {
	for _, path := range leftoverClipPaths(c, m) {
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			return errors.Join(errLeftoverUnclear, err)
		}
	}
	return nil
}

// pinEventLeftover opens exactly the files that the manifest names, and the clip.
// A nil output without an error means that the clip is gone.
// The deletion engine refuses a folder with anything else in it.
func pinEventLeftover(parent context.Context, c eventLeftovers, dir string) (inventory *ownedStagingInventory, output *eventPublishedOutput, m *eventRecoveryManifest, err error) {
	ctx, cancel := context.WithTimeout(parent, recordingFinalizeGrace)
	defer cancel()
	lease, err := recordingMediaOwnership.acquire(ctx)
	if err != nil {
		return nil, nil, nil, err
	}
	defer lease.release()
	if inventory, err = openOwnedStagingInventory(ctx, lease, dir); err != nil {
		return nil, nil, nil, err
	}
	data, missing, err := readRecoverySnapshot(ctx, inventory.root)
	if err != nil {
		return inventory, nil, nil, err
	}
	if missing {
		return inventory, nil, nil, errLeftoverUnpublished
	}
	if m, err = parseRecoveryManifest(data, c.id); err != nil {
		return inventory, nil, nil, err
	}
	if m.State != "published" || m.Partial {
		return inventory, nil, m, errLeftoverUnpublished
	}
	if leftoverClipAbsent(c, m) != nil {
		for _, clip := range leftoverClipPaths(c, m) {
			if output, err = pinLeftoverClip(ctx, lease, clip); !errors.Is(err, os.ErrNotExist) {
				break
			}
		}
		if err != nil {
			return inventory, nil, m, err
		}
	}
	names := []string{ownedCheckpointName, m.CaptureName, "concat.txt"}
	for _, input := range m.Inputs {
		names = append(names, input.Name)
	}
	for _, name := range names {
		if err := rememberLeftover(ctx, lease, inventory, name); err != nil {
			return inventory, output, m, fmt.Errorf("%s: %w", name, err)
		}
	}
	// The manifest that was read is the one that is now pinned.
	_, pinned, err := readOwnedStagingReleaseCheckpoint(ctx, lease, inventory)
	if err == nil && string(pinned) != string(data) {
		err = errLeftoverUnclear
	}
	if err == nil {
		err = inventory.Preflight(ctx, lease)
	}
	return inventory, output, m, err
}

func rememberLeftover(ctx context.Context, lease *mediaMutationLease, inventory *ownedStagingInventory, name string) error {
	fd, err := unix.Openat(int(inventory.root.Fd()), name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return err
	}
	file := os.NewFile(uintptr(fd), name)
	return errors.Join(inventory.Remember(ctx, lease, name, file), file.Close())
}

func pinLeftoverClip(ctx context.Context, lease *mediaMutationLease, path string) (output *eventPublishedOutput, result error) {
	directory, err := os.OpenFile(filepath.Dir(path), os.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW, 0)
	if err != nil {
		return nil, err
	}
	defer directory.Close()
	file, err := os.OpenFile(path, os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	return retainEventPublishedOutput(ctx, lease, path, file, directory)
}

// readLeftoverJoin finds out from concat.txt how the clip was joined.
func readLeftoverJoin(ctx context.Context, inventory *ownedStagingInventory, files []string) (*eventJoin, error) {
	entry := inventory.entries["concat.txt"]
	if entry.identity.Size > maxEventConcatPlanBytes {
		return nil, errLeftoverUnclear
	}
	data := make([]byte, entry.identity.Size)
	if _, err := entry.file.ReadAt(data, 0); err != nil {
		return nil, err
	}
	names := make([]string, len(files))
	for i, file := range files {
		names[i] = filepath.Base(file)
	}
	join, err := parseEventConcatPlan(string(data), names, "event.mp4")
	if err != nil || join == nil || !join.cut {
		return join, err
	}
	media, err := probeBridgeMedia(ctx, files[join.input], 0)
	if err != nil {
		return nil, err
	}
	for _, p := range media.packets {
		if p.dts < join.outpoint {
			join.frames++
		}
	}
	return join, nil
}

// parseEventConcatPlan is the inverse of eventConcatPlan and accepts nothing that
// function would not have written.
func parseEventConcatPlan(plan string, names []string, capture string) (*eventJoin, error) {
	join := &eventJoin{input: -1}
	file := -1
	for _, line := range strings.Split(plan, "\n") {
		key, value, _ := strings.Cut(line, " ")
		if key == "file" {
			file++
			continue
		}
		if line == "" {
			continue
		}
		v, err := strconv.ParseFloat(value, 64)
		if err != nil {
			return nil, errLeftoverUnclear
		}
		switch key {
		case "outpoint":
			join.input, join.cut, join.outpoint = file, true, v
		case "duration":
			join.input, join.duration = file, v
		case "inpoint":
			join.trim, join.inpoint = true, v
		default:
			return nil, errLeftoverUnclear
		}
	}
	if join.input < 0 && !join.trim {
		join = nil
		if file == len(names)-1 {
			join = &eventJoin{noCapture: true}
		}
	}
	if again, err := eventConcatPlan(names, capture, join); err != nil || again != plan {
		return nil, errLeftoverUnclear
	}
	return join, nil
}
