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

// Working files are kept when an event never got a complete clip. They are deleted
// like recordings, see deleteLeftoversBefore.

// The rest waits for the next pass, so that a large backlog does not hold the
// media lease for long.
const eventStagingExpiryLimit = 50

// Expiry scans names, not retained descriptors. Allow the four assembly
// artifacts in addition to a full inventory without increasing the pin limit.
const expiryEntryLimit = ownedStagingEntryLimit + 4

var eventStagingFileName = regexp.MustCompile(`^(pre_\d{3}\.mp4|event\.mp4|concat\.txt|recovery\.json|recovery-(owned-[0-9a-f]+|\d+)\.json\.tmp|assembly\.part|recovery(-retry)?\.part|recovery-concat\.txt)$`)

func deleteEventStagingBefore(ctx context.Context, lease *mediaMutationLease, camera string, cutoff time.Time, guard func() error) (deleted leftoverResult, failed error) {
	if guard == nil {
		return deleted, errPublishedDeletionRefused
	}
	temp := filepath.Join(camera, "temp")
	if info, err := os.Lstat(temp); errors.Is(err, os.ErrNotExist) || err == nil && !info.IsDir() {
		return deleted, nil
	} else if err != nil {
		return deleted, err
	}
	entries, err := os.ReadDir(temp)
	if err != nil {
		return deleted, err
	}
	for _, entry := range entries {
		if !entry.IsDir() || !recoveryStagingName.MatchString(entry.Name()) {
			continue
		}
		size, done, err := deleteEventStagingSet(ctx, lease, filepath.Join(temp, entry.Name()), cutoff, guard)
		if ctx.Err() != nil {
			return deleted, errors.Join(failed, ctx.Err())
		}
		failed = errors.Join(failed, err)
		if done {
			deleted.count++
			deleted.bytes += size
		}
		if deleted.count == eventStagingExpiryLimit {
			break
		}
	}
	if deleted.count > 0 {
		log.Printf("Deleted %d old event working folders in %s", deleted.count, temp)
	}
	return deleted, failed
}

// deleteEventStagingSet deletes a set only if it holds nothing but regular files
// that SimpleNVR writes there, all of them older than the cutoff.
func deleteEventStagingSet(ctx context.Context, lease *mediaMutationLease, dir string, cutoff time.Time, guard func() error) (size int64, done bool, result error) {
	set, err := openOwnedStagingInventory(ctx, lease, dir)
	if err != nil {
		return 0, false, err
	}
	defer func() { result = errors.Join(result, set.Close()) }()
	names, err := set.root.Readdirnames(expiryEntryLimit + 1)
	if err != nil && !errors.Is(err, io.EOF) {
		return 0, false, err
	}
	if len(names) > expiryEntryLimit {
		return 0, false, nil
	}
	// The age is that of the footage. Deleting a file changes the folder's own
	// time, so that one counts only for an empty folder.
	if len(names) == 0 && !time.Unix(set.rootID.Mtim.Unix()).Before(cutoff) {
		return 0, false, nil
	}
	for _, name := range names {
		var stat unix.Stat_t
		if err := unix.Fstatat(int(set.root.Fd()), name, &stat, unix.AT_SYMLINK_NOFOLLOW); err != nil {
			return 0, false, err
		}
		if !eventStagingFileName.MatchString(name) || stat.Mode&unix.S_IFMT != unix.S_IFREG || !time.Unix(stat.Mtim.Unix()).Before(cutoff) {
			return 0, false, nil
		}
		size += stat.Size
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
			return 0, false, err
		}
		if err := unix.Unlinkat(int(set.root.Fd()), name, 0); err != nil {
			return 0, false, err
		}
	}
	if err := errors.Join(set.check(ctx, lease), guard()); err != nil {
		return 0, false, err
	}
	// Refused by the filesystem if anything arrived meanwhile.
	if err := unix.Unlinkat(int(set.parent.Fd()), filepath.Base(dir), unix.AT_REMOVEDIR); err != nil {
		return 0, false, err
	}
	return size, true, set.parent.Sync()
}
