package main

import (
	"context"
	"errors"
	"io"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

// Working files are kept when an event never got a complete clip. They expire at
// the camera's retention, like recordings. A running event is far younger than
// the shortest retention of one day.

// The rest waits for the next pass, so that a large backlog does not hold the
// media lease for long.
const eventStagingExpiryLimit = 50

var eventStagingFileName = regexp.MustCompile(`^(pre_\d{3}\.mp4|event\.mp4|concat\.txt|recovery\.json|recovery-(owned-[0-9a-f]+|\d+)\.json\.tmp)$`)

func expireEventStagingLeased(ctx context.Context, lease *mediaMutationLease, camera string, retention time.Duration, guard func() error) error {
	if retention <= 0 || guard == nil {
		return errCameraRetention
	}
	temp := filepath.Join(camera, "temp")
	if info, err := os.Lstat(temp); errors.Is(err, os.ErrNotExist) || err == nil && !info.IsDir() {
		return nil
	} else if err != nil {
		return err
	}
	entries, err := os.ReadDir(temp)
	if err != nil {
		return err
	}
	cutoff := time.Now().Add(-retention)
	deleted := 0
	var failed error
	for _, entry := range entries {
		if !entry.IsDir() || !recoveryStagingName.MatchString(entry.Name()) {
			continue
		}
		done, err := expireEventStagingSet(ctx, lease, filepath.Join(temp, entry.Name()), cutoff, guard)
		if ctx.Err() != nil {
			return errors.Join(failed, ctx.Err())
		}
		failed = errors.Join(failed, err)
		if done {
			deleted++
		}
		if deleted == eventStagingExpiryLimit {
			break
		}
	}
	if deleted > 0 {
		log.Printf("Deleted %d expired event working folders in %s", deleted, temp)
	}
	return failed
}

// expireEventStagingSet deletes a set only if it holds nothing but regular files
// that SimpleNVR writes there, all of them older than the cutoff.
func expireEventStagingSet(ctx context.Context, lease *mediaMutationLease, dir string, cutoff time.Time, guard func() error) (done bool, result error) {
	set, err := openOwnedStagingInventory(ctx, lease, dir)
	if err != nil {
		return false, err
	}
	defer func() { result = errors.Join(result, set.Close()) }()
	names, err := set.root.Readdirnames(ownedStagingEntryLimit + 1)
	if err != nil && !errors.Is(err, io.EOF) {
		return false, err
	}
	if len(names) > ownedStagingEntryLimit {
		return false, nil
	}
	// The age is that of the footage. Deleting a file changes the folder's own
	// time, so that one counts only for an empty folder.
	if len(names) == 0 && !time.Unix(set.rootID.Mtim.Unix()).Before(cutoff) {
		return false, nil
	}
	for _, name := range names {
		var stat unix.Stat_t
		if err := unix.Fstatat(int(set.root.Fd()), name, &stat, unix.AT_SYMLINK_NOFOLLOW); err != nil {
			return false, err
		}
		if !eventStagingFileName.MatchString(name) || stat.Mode&unix.S_IFMT != unix.S_IFREG || !time.Unix(stat.Mtim.Unix()).Before(cutoff) {
			return false, nil
		}
	}
	// The manifest goes last, so an interrupted deletion leaves a folder that
	// still says what it was.
	slices.SortFunc(names, func(a, b string) int {
		if am, bm := a == ownedCheckpointName, b == ownedCheckpointName; am != bm {
			if am {
				return 1
			}
			return -1
		}
		return strings.Compare(a, b)
	})
	for _, name := range names {
		if err := errors.Join(set.check(ctx, lease), guard()); err != nil {
			return false, err
		}
		if err := unix.Unlinkat(int(set.root.Fd()), name, 0); err != nil {
			return false, err
		}
	}
	if err := errors.Join(set.check(ctx, lease), guard()); err != nil {
		return false, err
	}
	// Refused by the filesystem if anything arrived meanwhile.
	if err := unix.Unlinkat(int(set.parent.Fd()), filepath.Base(dir), unix.AT_REMOVEDIR); err != nil {
		return false, err
	}
	return true, set.parent.Sync()
}
