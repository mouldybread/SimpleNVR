package main

import (
	"context"
	"errors"
	"log"
	"path/filepath"
	"time"

	"golang.org/x/sys/unix"
)

// A recording that could not be published or recovered stays in the camera folder
// as an .mp4.tmp file, for example after a power loss. The working files of an
// event stay in temp/ when it never got a complete clip. Both are kept for as long
// as the camera's recordings are, and then go by age or by the disk limit like them.

type leftoverResult struct {
	count int
	bytes int64
}

// leftoverMinAge keeps files that are in use out of reach: they are always written
// far more recently. It equals the shortest retention.
const leftoverMinAge = 24 * time.Hour

// deleteLeftoversBefore deletes what was last written before the cutoff.
func deleteLeftoversBefore(ctx context.Context, lease *mediaMutationLease, camera string, cutoff time.Time, guard func() error) (leftoverResult, error) {
	if latest := time.Now().Add(-leftoverMinAge); cutoff.After(latest) {
		cutoff = latest
	}
	sets, setErr := deleteEventStagingBefore(ctx, lease, camera, cutoff, guard)
	temps, tempErr := deleteRecordingTempsBefore(ctx, lease, camera, cutoff, guard)
	return leftoverResult{sets.count + temps.count, sets.bytes + temps.bytes}, errors.Join(setErr, tempErr)
}

func deleteRecordingTempsBefore(ctx context.Context, lease *mediaMutationLease, camera string, cutoff time.Time, guard func() error) (deleted leftoverResult, failed error) {
	if guard == nil || !lease.held() {
		return deleted, errPublishedDeletionRefused
	}
	root, err := openCameraDirectoryNoFollow(camera)
	if errors.Is(err, unix.ENOENT) {
		return deleted, nil
	} else if err != nil {
		return deleted, err
	}
	defer root.Close()
	names, err := readDirNamesLimited(root)
	if err != nil {
		return deleted, err
	}
	for _, name := range names {
		if !isStampedTemporaryName(name) {
			continue
		}
		if err := guard(); err != nil {
			return deleted, errors.Join(failed, err)
		}
		var stat unix.Stat_t
		err := unix.Fstatat(int(root.Fd()), name, &stat, unix.AT_SYMLINK_NOFOLLOW)
		if err == nil {
			if stat.Mode&unix.S_IFMT != unix.S_IFREG || !time.Unix(stat.Mtim.Unix()).Before(cutoff) {
				continue
			}
			err = unix.Unlinkat(int(root.Fd()), name, 0)
		}
		if err == nil {
			deleted.count++
			deleted.bytes += stat.Size
		} else if !errors.Is(err, unix.ENOENT) {
			failed = errors.Join(failed, err)
		}
	}
	if deleted.count > 0 {
		log.Printf("Deleted %d old unfinished recordings in %s", deleted.count, filepath.Base(camera))
	}
	return deleted, failed
}
